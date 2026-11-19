#!/usr/bin/env python3
"""One-command, fail-closed launchers for model and live E2E acceptance."""
from __future__ import annotations

import argparse
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import urllib.error
import urllib.request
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
    for key in ("E2E_TOKEN_FILE", "SYSFIELD_COOKIE_FILE"):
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
    if values.get("SYSFIELD_COOKIE_FILE"):
        raise ValueError("SYSFIELD_COOKIE_FILE is not supported; use E2E_TOKEN_FILE")
    token_file = values.get("E2E_TOKEN_FILE")
    if not token_file:
        raise ValueError("E2E_TOKEN_FILE is required")
    return values


def test_environment(config: dict[str, str], token_file: str | None = None) -> dict[str, str]:
    env = os.environ.copy()
    env.update(config)
    if token_file:
        env["E2E_TOKEN_FILE"] = token_file
    env.pop("SYSFIELD_COOKIE_FILE", None)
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


def preflight_live(config: dict[str, str]) -> dict[str, str]:
    config = settings("live", dict(config))
    token_path = Path(config["E2E_TOKEN_FILE"])
    try:
        stat = token_path.stat()
    except OSError as error:
        raise ValueError(f"E2E_TOKEN_FILE cannot be read: {error}") from error
    if not token_path.is_file():
        raise ValueError("E2E_TOKEN_FILE must be a regular file")
    if stat.st_mode & 0o077:
        raise ValueError("E2E_TOKEN_FILE permissions must be 0600 or tighter")
    if not token_path.read_text(encoding="utf-8").strip():
        raise ValueError("E2E_TOKEN_FILE is empty")
    request = urllib.request.Request(config["E2E_BASE_URL"] + "/health")
    try:
        with urllib.request.urlopen(request, timeout=15) as response:
            if response.status != 200:
                raise ValueError(f"live endpoint health check returned HTTP {response.status}")
    except (OSError, urllib.error.HTTPError) as error:
        raise ValueError(f"live endpoint health check failed: {error}") from error
    return config


def run_suite(suite: str, config: dict[str, str]) -> int:
    config = preflight_live(config) if suite == "live" else settings(suite, dict(config))
    work_dir = Path(tempfile.mkdtemp(prefix=f"sysfield-e2e-{suite}-"))
    report = work_dir / "results.xml"
    print(f"report directory: {work_dir}", flush=True)
    if suite == "dsh":
        config["E2E_DSH_ARTIFACT_DIR"] = str(work_dir / "dsh")
        subprocess.run(["docker", "build", "--network", "host", "--target", "headless", "-f", "deploy/tools/dsh/Dockerfile", "-t", "sysfield-dsh-headless:test", "."], cwd=ROOT, env=test_environment(config), check=True)
        result = subprocess.run([sys.executable, "-m", "pytest", "tests/e2e/cases/single_host/test_dsh.py", "-v", "--junitxml", str(report)], cwd=ROOT, env=test_environment(config), check=False)
    else:
        result = subprocess.run([sys.executable, "-m", "pytest", "tests/e2e/cases/external/test_live.py", "-v", "--junitxml", str(report)], cwd=ROOT, env=test_environment(config), check=False)
    outcome = test_result(report, result.returncode)
    print(f"{suite}: {outcome}\nreport directory: {work_dir}")
    return 0 if outcome["status"] == "passed" else 1


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("suite", choices=("dsh", "live", "live-preflight"))
    parser.add_argument("--env-file", type=Path)
    args = parser.parse_args()
    values = dict(os.environ)
    try:
        if args.env_file:
            values.update(read_config(args.env_file))
        if args.suite == "live-preflight":
            preflight_live(values)
            print("live E2E configuration and health check passed")
            return 0
        return run_suite(args.suite, values)
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        print(redact(str(error), list(values.values())), file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
