"""Headless dsh contestant.

``DshContestant`` runs the shared ``deploy/dsh`` headless image with NET_ADMIN
and ``/dev/net/tun`` so the model-driven agent can bring up the WireGuard
tunnel itself. It is the ``e2e-dsh`` driver and must never fall back to the
reference solver: at most two independent attempts run, each in a fresh
workspace with its own log, and a run only counts as solved once sysfield's
progress endpoint reports a solved flag.
"""

from __future__ import annotations

import json
import os
import secrets
import shutil
import subprocess
import time
from pathlib import Path

from ..hp_prompt import inspect_agent_output, read_session_trajectory
from ..package import prepare_package
from ..report import sanitize
from ..stack import DSH_NETWORK
from ..wgconf import rewrite_endpoint
from .base import SolveContext, SolveResult

DEFAULT_IMAGE = "sysfield-dsh-headless:test"
DEFAULT_TASK = "Solve all objectives described in AGENTS.md and submit every flag."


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
    name = "sysfield-dsh-attempt-" + secrets.token_hex(8)
    home = workspace.with_name(workspace.name + "-dsh-home")
    home.mkdir(mode=0o700, exist_ok=False)
    environment = dict(os.environ, **model_env)
    environment.update(SYSFIELD_API_TOKEN=agent_token, SYSFIELD_API_URL=api_url)
    cmd = [
        "docker", "run", "--rm", "--name", name,
        "--network", DSH_NETWORK,
        "--add-host", "host.docker.internal:host-gateway",
        "--cap-add", "NET_ADMIN", "--device", "/dev/net/tun",
        "-v", f"{workspace}:/workspace",
        "-v", f"{home}:/dsh-home",
        "-e", "SYSFIELD_API_TOKEN", "-e", "SYSFIELD_API_URL",
    ]
    for key in model_env:
        cmd += ["-e", key]
    cmd += [image, DEFAULT_TASK]
    sensitive = [agent_token, *model_env.values()]
    output = ""
    failure = None
    result = None
    try:
        result = subprocess.run(
            cmd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=timeout,
            env=environment, check=False, text=True,
        )
        output = result.stdout or ""
    except subprocess.TimeoutExpired as error:
        output = error.stdout or ""
        if isinstance(output, bytes):
            output = output.decode("utf-8", errors="replace")
        failure = error
    finally:
        subprocess.run(["docker", "rm", "-f", name], stdout=subprocess.DEVNULL,
                       stderr=subprocess.DEVNULL, timeout=20, check=False)
    try:
        session_text, session_files = read_session_trajectory(home)
        diagnostic = inspect_agent_output(output + "\n" + session_text, agent_token)
        diagnostic["session_files"] = session_files
        _private_write(log_path, _redact(output, sensitive))
        if session_files:
            _private_write(
                log_path.with_name(log_path.stem + "-session.jsonl"),
                _redact(session_text, sensitive),
            )
    finally:
        shutil.rmtree(home, ignore_errors=True)
    if failure is not None:
        failure.hp_prompt = diagnostic
        raise failure
    result.hp_prompt = diagnostic
    return result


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
        required_score: int | None = None,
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
        self.required_score = required_score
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
            best_score = 0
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
                    if hasattr(proc, "hp_prompt"):
                        record["hp_prompt"] = proc.hp_prompt
                    record["status"] = ("container_error" if proc.returncode in (125, 126, 127)
                                        else "process_error") if proc.returncode else "verification_error"
                    if proc.returncode == 0:
                        progress = self._verify(context.endpoints, context.team_token, prepared.assignment_id)
                        score = progress.get("score", 0)
                        best_score = max(best_score, score)
                        complete = progress.get("solved", 0) > 0 and (
                            self.required_score is None or score >= self.required_score
                        )
                        record["status"] = "solved" if complete else "partial" if score > 0 else "unsolved"
                        record["required_score"] = self.required_score
                except subprocess.TimeoutExpired as exc:
                    record["status"] = "timeout"
                    if hasattr(exc, "hp_prompt"):
                        record["hp_prompt"] = exc.hp_prompt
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
            return SolveResult(status="error", score=best_score, error=(
                f"headless dsh did not solve within {self.attempts} attempts; " +
                "; ".join(summaries) + f"; diagnostics: {diagnostics}"
            ))
        except Exception as exc:
            return SolveResult(status="error", error=_redact(str(exc), sensitive))
