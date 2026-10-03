#!/usr/bin/env python3
"""One-command, fail-closed launchers for model and live E2E acceptance."""
from __future__ import annotations

import argparse
import contextlib
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
import xml.etree.ElementTree as ET
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parents[1]


def read_config(path: Path) -> dict[str, str]:
    values: dict[str, str] = {}
    for number, raw in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        key, sep, value = line.partition("=")
        if not sep or not re.fullmatch(r"[A-Z_][A-Z0-9_]*", key.strip()):
            raise ValueError(f"invalid config line {number}")
        value = value.strip()
        if value[:1] in {"'", '"'}:
            quote = value[0]
            if len(value) < 2 or value[-1] != quote:
                raise ValueError(f"unterminated value on line {number}")
            value = value[1:-1]
        values[key.strip()] = value
    for key in ("E2E_TOKEN_FILE", "CYBERFIELD_COOKIE_FILE"):
        if values.get(key):
            path_value = Path(values[key])
            values[key] = str((path.parent / path_value).resolve() if not path_value.is_absolute() else path_value)
    return values


def validate_url(value: str) -> str:
    parsed = urlsplit(value)
    if parsed.scheme not in {"http", "https"} or not parsed.netloc or parsed.username or parsed.password or parsed.query or parsed.fragment:
        raise ValueError("E2E_BASE_URL must be a clean HTTP(S) origin without credentials or query data")
    return value.rstrip("/")


def settings(suite: str, values: dict[str, str]) -> dict[str, str]:
    if suite == "dsh":
        if not (values.get("DEEPSEEK_API_KEY") or values.get("LLM_API_KEY")):
            raise ValueError("模型网关密钥未设置：DEEPSEEK_API_KEY or LLM_API_KEY")
        return values
    values["E2E_BASE_URL"] = validate_url(values.get("E2E_BASE_URL", ""))
    if not (values.get("E2E_TOKEN_FILE") or values.get("CYBERFIELD_COOKIE_FILE")):
        raise ValueError("token file or cookie file is required")
    if values.get("E2E_TOKEN_FILE") and not Path(values["E2E_TOKEN_FILE"]).is_file():
        raise ValueError("E2E_TOKEN_FILE does not exist")
    return values


def test_environment(config: dict[str, str], token_file: str | None = None) -> dict[str, str]:
    env = os.environ.copy()
    env.update(config)
    if token_file:
        env["E2E_TOKEN_FILE"] = token_file
    env.pop("CYBERFIELD_COOKIE_FILE", None)
    env["PYTHONDONTWRITEBYTECODE"] = "1"
    return env


def redact(text: str, secrets: list[str]) -> str:
    for secret in secrets:
        if secret:
            text = text.replace(secret, "[redacted]")
    return re.sub(r"\bcf_[A-Za-z0-9_-]{20,}\b", "[credential]", text)


def test_result(report: Path, exit_code: int) -> dict[str, object]:
    if exit_code != 0:
        return {"status": "failed", "reason": f"pytest exit code {exit_code}"}
    try:
        root = ET.parse(report).getroot()
        cases = root.findall(".//testcase")
        skipped = root.findall(".//skipped")
        failures = root.findall(".//failure") + root.findall(".//error")
    except (OSError, ET.ParseError) as error:
        return {"status": "failed", "reason": f"invalid JUnit report: {error}"}
    if not cases or skipped or failures:
        return {"status": "failed", "reason": f"cases={len(cases)} skipped={len(skipped)} failures={len(failures)}"}
    return {"status": "passed", "cases": len(cases)}


@contextlib.contextmanager
def live_token(config: dict[str, str], work_dir: Path, admin_factory=None):
    existing = config.get("E2E_TOKEN_FILE")
    if existing:
        yield existing
        return
    os.environ["CYBERFIELD_COOKIE_FILE"] = config["CYBERFIELD_COOKIE_FILE"]
    sys.path.insert(0, str(ROOT / "scripts"))
    import lib
    admin = admin_factory(config) if admin_factory else None
    body = {
        "name": "temporary live E2E runner", "service": "e2e-runner",
        "scopes": ["e2e:run", "scenario:publish"],
        "expires_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() + 3600)),
    }
    result = admin.post("/v1/credentials", body) if admin else lib.http_json(config["E2E_BASE_URL"] + "/v1/credentials", "POST", body, authenticated=True)
    credential, raw = result.get("credential", {}), result.get("token")
    if not credential.get("id") or not raw:
        raise ValueError("live endpoint did not return a scoped E2E credential")
    path = work_dir / "live-e2e.token"
    path.write_text(raw + "\n", encoding="utf-8")
    path.chmod(0o600)
    try:
        yield str(path)
    finally:
        try:
            if admin:
                admin.request("DELETE", "/v1/credentials/" + credential["id"])
            else:
                lib.http_json(config["E2E_BASE_URL"] + "/v1/credentials/" + credential["id"], "DELETE", authenticated=True)
        finally:
            path.unlink(missing_ok=True)


def run_suite(suite: str, config: dict[str, str]) -> int:
    config = settings(suite, dict(config))
    work_dir = Path(tempfile.mkdtemp(prefix=f"cyberfield-e2e-{suite}-"))
    report = work_dir / "results.xml"
    print(f"report directory: {work_dir}", flush=True)
    if suite == "dsh":
        config["E2E_DSH_ARTIFACT_DIR"] = str(work_dir / "dsh")
        subprocess.run(["docker", "build", "--network", "host", "--target", "headless", "-f", "deploy/dsh/Dockerfile", "-t", "cyberfield-dsh-headless:test", "."], cwd=ROOT, env=test_environment(config), check=True)
        result = subprocess.run([sys.executable, "-m", "pytest", "tests/e2e/test_dsh.py", "-v", "--junitxml", str(report)], cwd=ROOT, env=test_environment(config), check=False)
    else:
        with live_token(config, work_dir) as token_file:
            result = subprocess.run([sys.executable, "-m", "pytest", "tests/e2e/test_live.py", "-v", "--junitxml", str(report)], cwd=ROOT, env=test_environment(config, token_file), check=False)
    outcome = test_result(report, result.returncode)
    print(f"{suite}: {outcome}\nreport directory: {work_dir}")
    return 0 if outcome["status"] == "passed" else 1


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("suite", choices=("dsh", "live"))
    parser.add_argument("--env-file", type=Path)
    args = parser.parse_args()
    values = dict(os.environ)
    try:
        if args.env_file:
            values.update(read_config(args.env_file))
        return run_suite(args.suite, values)
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        print(redact(str(error), list(values.values())), file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
