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
import re
import secrets
import shutil
import subprocess
import time
from pathlib import Path

from ..auth import team_session
from ..hp_prompt import inspect_agent_output, read_session_trajectory
from ..package import list_assignments, prepare_package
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


def _remove_root_owned(home: Path) -> None:
    """The container runs as root; clear its tree from a helper so the host's
    temporary-directory cleanup does not trip over root-owned directories."""
    subprocess.run(
        ["docker", "run", "--rm", "-v", f"{home}:/dsh-home", "alpine:3.22",
         "sh", "-c", "rm -rf /dsh-home/* /dsh-home/.[!.]* /dsh-home/..?*"],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=30, check=False)


def _restore_workspace_owner(workspace: Path) -> None:
    """Hand files the root agent created in /workspace back to the host user,
    so the caller's temporary directory can be removed and inspected."""
    subprocess.run(
        ["docker", "run", "--rm", "-v", f"{workspace}:/workspace", "alpine:3.22",
         "sh", "-c", f"chown -R {os.getuid()}:{os.getgid()} /workspace"],
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=30, check=False)


def _docker_run(image, workspace, api_url, agent_token, model_env, timeout, log_path, *, task=DEFAULT_TASK):
    name = "sysfield-dsh-attempt-" + secrets.token_hex(8)
    home = workspace.with_name(workspace.name + "-dsh-home")
    home.mkdir(mode=0o700, exist_ok=False)
    # A gateway whose model catalog differs from the shipped dsh defaults needs
    # an explicit model. Write the user-settings section the profile reads.
    model = os.environ.get("E2E_DSH_MODEL") or os.environ.get("DSH_MODEL")
    if model:
        if not re.fullmatch(r"[A-Za-z0-9._-]+", model):
            raise ValueError("E2E_DSH_MODEL must be a provider model id")
        settings = home / "settings.yaml"
        settings.write_text(
            "agent-default-model:\n"
            "  provider: deepseek-official\n"
            f"  model: {model}\n", encoding="utf-8")
        os.chmod(settings, 0o600)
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
    cmd += [image, task]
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
        _remove_root_owned(home)
        shutil.rmtree(home, ignore_errors=True)
        _restore_workspace_owner(workspace)
    if failure is not None:
        failure.hp_prompt = diagnostic
        raise failure
    result.hp_prompt = diagnostic
    return result


def _verify_solved(endpoints, team_token, assignment_id) -> dict:
    from ..auth import team_session

    client = team_session(endpoints, team_token)
    progress = client.get(f"/v1/contestant/assignments/{assignment_id}/progress")
    return {
        "solved": progress.get("solved", 0),
        "total": len(progress.get("items", [])),
        "score": progress.get("score", 0),
    }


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
        endpoint_host: str | None = "host.docker.internal",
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
        # A single-host stack runs the WireGuard gateway on this host, so the
        # container reaches it as host.docker.internal. A worker lab keeps the
        # package endpoint (the worker's address) because the gateway lives
        # there and the control host routes to it.
        self.endpoint_host = endpoint_host
        self._run = run or _docker_run
        self._prepare = prepare or prepare_package
        self._verify = verify or _verify_solved

    def solve(self, context: SolveContext) -> SolveResult:
        """Solve the team's current active assignment (the ``e2e-dsh`` contract)."""
        try:
            if not self.model_env:
                return SolveResult(status="error", error="missing model configuration")
            prepared = self._prepare(
                context.endpoints, context.team_token, context.workspace / "package"
            )
            return self._run_prepared(context, prepared)
        except Exception as exc:
            return SolveResult(status="error", error=_redact(str(exc), [context.team_token]))

    def solve_all(self, context: SolveContext, on_solved=None) -> SolveResult:
        """Solve every assignment in ordinal order, switching between them.

        Activating an assignment makes it the team's active problem; the
        platform suspends the others, so this is also the contestant's scenario
        switch and environment recycling path. Every assignment has to be
        solved on its own; a partial run returns the failure of the first
        unsolved scenario. ``on_solved(assignment_id)`` runs right after each
        scenario is solved, so a suite can judge the system while the team is
        still playing; an exception it raises fails the run like any other.
        """
        if not self.model_env:
            return SolveResult(status="error", error="missing model configuration")
        sensitive = [context.team_token, *self.model_env.values()]
        try:
            client = team_session(context.endpoints, context.team_token)
            # An observer seat also lists the observed team's assignments; only
            # the team's own red assignments are its problems to solve.
            assignments = [item for item in
                           list_assignments(context.endpoints, context.team_token, client=client)
                           if item.get("seat_role") != "blue"]
            total = 0
            for index, assignment in enumerate(assignments):
                assignment_id = assignment["assignment_id"]
                client.post(f"/v1/contestant/assignments/{assignment_id}/activate")
                self._wait_ready(client, assignment_id)
                workspace = context.workspace / f"scenario-{index}"
                workspace.mkdir(parents=True, exist_ok=True, mode=0o700)
                prepared = self._prepare(
                    context.endpoints, context.team_token, workspace,
                    assignment_id=assignment_id, client=client,
                )
                result = self._run_prepared(context, prepared, label=f"scenario-{index}-")
                if not result.solved:
                    return result
                total += result.score
                if on_solved:
                    on_solved(assignment_id)
            return SolveResult(status="correct", score=total)
        except Exception as exc:
            return SolveResult(status="error", error=_redact(str(exc), sensitive))

    def _wait_ready(self, client, assignment_id: str) -> None:
        """Wait until activating this assignment produced a ready environment."""
        deadline = time.monotonic() + self.timeout
        last = "not listed"
        while True:
            me = client.get("/v1/contestant/me")
            for assignment in me.get("assignments", []):
                if assignment.get("assignment_id") != assignment_id:
                    continue
                last = (f"phase={assignment.get('phase')} outcome={assignment.get('outcome')} "
                        f"failure={assignment.get('failure_message') or ''}")
                outcome = assignment.get("outcome")
                if outcome == "ready":
                    return
                if outcome == "failed":
                    raise RuntimeError(f"assignment {assignment_id} failed: {last}")
                break
            if time.monotonic() >= deadline:
                raise RuntimeError(f"timed out waiting for assignment {assignment_id}: {last}")
            time.sleep(1.0)

    def _run_prepared(self, context: SolveContext, prepared, *, label: str = "") -> SolveResult:
        sensitive = [context.team_token, *(self.model_env or {}).values(), prepared.agent_token]
        try:
            diagnostics = self.artifact_dir or context.workspace
            diagnostics.mkdir(parents=True, exist_ok=True, mode=0o700)
            api_url = _bridge_url(context.endpoints.web)
            summaries = []
            best_score = 0
            for attempt in range(1, self.attempts + 1):
                workspace = context.workspace / f"{label}attempt-{attempt}"
                shutil.copytree(prepared.workspace, workspace)
                if self.endpoint_host:
                    rewrite_endpoint(workspace / "wg0.conf", self.endpoint_host)
                log_path = diagnostics / f"{label}attempt-{attempt}.log"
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
                        solved = progress.get("solved", 0)
                        # A custom verifier may only report the solved count;
                        # then "all objectives" is exactly what it reported.
                        total = progress.get("total", solved)
                        complete = solved > 0 and solved == total and (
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
                    _private_write(diagnostics / f"{label}attempt-{attempt}.json",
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
