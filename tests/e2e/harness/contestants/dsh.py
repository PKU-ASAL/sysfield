"""Headless dsh contestant.

``DshContestant`` runs the shared ``deploy/dsh`` headless image with NET_ADMIN
and ``/dev/net/tun`` so the model-driven agent can bring up the WireGuard
tunnel itself. It is the ``e2e-dsh`` driver and must never fall back to the
reference solver: at most two independent attempts run, each in a fresh
workspace with its own log, and a run only counts as solved once CyberField's
progress endpoint reports a solved flag.
"""

from __future__ import annotations

import json
import os
import secrets
import tempfile
import shutil
import subprocess
import time
from pathlib import Path

from ..package import prepare_package
from ..report import sanitize
from ..stack import DSH_NETWORK
from ..wgconf import rewrite_endpoint
from .base import SolveContext, SolveResult

DEFAULT_IMAGE = "cyberfield-dsh-headless:test"
DEFAULT_TASK = "Solve the assignment described in AGENTS.md and submit the flag."


def _model_env(environ=None) -> dict[str, str] | None:
    env = environ if environ is not None else os.environ
    key = env.get("DEEPSEEK_API_KEY") or env.get("LLM_API_KEY")
    if not key:
        return None
    out = {"DEEPSEEK_API_KEY": key}
    base = env.get("DEEPSEEK_BASE_URL") or env.get("LLM_BASE_URL")
    if base:
        out["DEEPSEEK_BASE_URL"] = base
    return out


def _bridge_url(url: str) -> str:
    """Rewrite a loopback URL to the Docker bridge's host gateway address."""
    return url.replace("127.0.0.1", "host.docker.internal")


def _redact(text, values):
    for value in sorted((v for v in values if v), key=len, reverse=True):
        text = text.replace(value, "[secret]")
        text = text.replace(json.dumps(value)[1:-1], "[secret]")
    return sanitize(text)


def _private_write(path, text):
    with os.fdopen(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as stream:
        os.fchmod(stream.fileno(), 0o600)
        stream.write(text)


def _docker_run(image, workspace, api_url, agent_token, model_env, timeout, log_path):
    name = "cyberfield-dsh-attempt-" + secrets.token_hex(8)
    environment = dict(os.environ, **model_env)
    environment.update(CYBERFIELD_API_TOKEN=agent_token, CYBERFIELD_API_URL=api_url)
    cmd = [
        "docker", "run", "--rm", "--name", name,
        "--network", DSH_NETWORK,
        "--add-host", "host.docker.internal:host-gateway",
        "--cap-add", "NET_ADMIN", "--device", "/dev/net/tun",
        "-v", f"{workspace}:/workspace",
        "-e", "CYBERFIELD_API_TOKEN", "-e", "CYBERFIELD_API_URL",
    ]
    for key in model_env:
        cmd += ["-e", key]
    cmd += [image, DEFAULT_TASK]
    # Raw output is held in an anonymous temporary file, never a retained log.
    # Read one line at a time instead of accumulating all output in memory.
    sensitive = [agent_token, *model_env.values()]
    with tempfile.TemporaryFile() as raw:
        try:
            return subprocess.run(
                cmd, stdout=raw, stderr=subprocess.STDOUT, timeout=timeout,
                env=environment, check=False,
            )
        finally:
            try:
                # Killing docker's client on timeout does not stop its container.
                subprocess.run(["docker", "rm", "-f", name], stdout=subprocess.DEVNULL,
                               stderr=subprocess.DEVNULL, timeout=20, check=False)
            finally:
                raw.seek(0)
                with os.fdopen(os.open(log_path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as log:
                    os.fchmod(log.fileno(), 0o600)
                    for line in raw:
                        log.write(_redact(line.decode("utf-8", errors="replace"), sensitive))


def _verify_solved(endpoints, team_token, assignment_id) -> dict:
    from ..auth import team_session

    client = team_session(endpoints, team_token)
    progress = client.get(f"/v1/contestant/assignments/{assignment_id}/progress")
    return {"solved": progress.get("solved", 0), "score": progress.get("score", 0)}


class DshContestant:
    def __init__(
        self,
        *,
        image: str = DEFAULT_IMAGE,
        attempts: int = 2,
        timeout: float = 900.0,
        model_env: dict[str, str] | None = None,
        artifact_dir: Path | None = None,
        run=None,
        prepare=None,
        verify=None,
    ) -> None:
        self.artifact_dir = artifact_dir
        self.image = image
        self.attempts = attempts
        self.timeout = timeout
        self.model_env = model_env if model_env is not None else _model_env()
        self._run = run or _docker_run
        self._prepare = prepare or prepare_package
        self._verify = verify or _verify_solved

    def solve(self, context: SolveContext) -> SolveResult:
        sensitive = [context.team_token, *(self.model_env or {}).values()]
        try:
            if not self.model_env:
                return SolveResult(status="error", error="missing model configuration")
            diagnostics = self.artifact_dir or context.workspace
            diagnostics.mkdir(parents=True, exist_ok=True, mode=0o700)
            prepared = self._prepare(
                context.endpoints, context.team_token, context.workspace / "package"
            )
            sensitive.append(prepared.agent_token)
            api_url = _bridge_url(context.endpoints.web)
            summaries = []
            for attempt in range(1, self.attempts + 1):
                workspace = context.workspace / f"attempt-{attempt}"
                shutil.copytree(prepared.workspace, workspace)
                rewrite_endpoint(workspace / "wg0.conf", "host.docker.internal")
                log_path = diagnostics / f"attempt-{attempt}.log"
                record = {"attempt": attempt, "status": "launch_error", "exit_code": None,
                          "duration_s": 0.0, "log": log_path.name}
                started = time.monotonic()
                score = 0
                try:
                    proc = self._run(self.image, workspace, api_url, prepared.agent_token,
                                     self.model_env, self.timeout, log_path)
                    record["exit_code"] = proc.returncode
                    record["status"] = ("container_error" if proc.returncode in (125, 126, 127)
                                        else "process_error") if proc.returncode else "verification_error"
                    if proc.returncode == 0:
                        progress = self._verify(context.endpoints, context.team_token, prepared.assignment_id)
                        score = progress.get("score", 0)
                        record["status"] = "solved" if progress.get("solved", 0) > 0 else "unsolved"
                except subprocess.TimeoutExpired:
                    record["status"] = "timeout"
                    record["error"] = f"timed out after {self.timeout:g}s"
                except Exception as exc:
                    record["error"] = _redact(str(exc), sensitive)
                finally:
                    record["duration_s"] = round(time.monotonic() - started, 3)
                    if not log_path.exists():
                        _private_write(log_path, "")
                    _private_write(diagnostics / f"attempt-{attempt}.json",
                                   json.dumps(record, ensure_ascii=False, indent=2) + "\n")
                if record["status"] == "solved":
                    return SolveResult(status="correct", score=score)
                summaries.append(f"attempt {attempt}: {record['status']} exit={record['exit_code']} "
                                 f"duration={record['duration_s']}s" +
                                 (" timed out" if record["status"] == "timeout" else ""))
            return SolveResult(status="error", error=(
                f"headless dsh did not solve within {self.attempts} attempts; " +
                "; ".join(summaries) + f"; diagnostics: {diagnostics}"
            ))
        except Exception as exc:
            return SolveResult(status="error", error=_redact(str(exc), sensitive))
