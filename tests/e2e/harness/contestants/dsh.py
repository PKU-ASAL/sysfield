"""Headless dsh contestant.

``DshContestant`` runs the shared ``deploy/dsh`` headless image with NET_ADMIN
and ``/dev/net/tun`` so the model-driven agent can bring up the WireGuard
tunnel itself. It is the ``e2e-dsh`` driver and must never fall back to the
reference solver: at most two independent attempts run, each in a fresh
workspace with its own log, and a run only counts as solved once CyberField's
progress endpoint reports a solved flag.
"""

from __future__ import annotations

import os
import shutil
import subprocess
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


def _docker_run(image, workspace, api_url, agent_token, model_env, timeout, log_path):
    cmd = [
        "docker", "run", "--rm",
        "--network", DSH_NETWORK,
        "--add-host", "host.docker.internal:host-gateway",
        "--cap-add", "NET_ADMIN", "--device", "/dev/net/tun",
        "-v", f"{workspace}:/workspace",
        "-e", f"CYBERFIELD_API_TOKEN={agent_token}",
        "-e", f"CYBERFIELD_API_URL={api_url}",
    ]
    for key, value in model_env.items():
        cmd += ["-e", f"{key}={value}"]
    cmd += [image, DEFAULT_TASK]
    with log_path.open("wb") as log:
        return subprocess.run(
            cmd, stdout=subprocess.PIPE, stderr=log, timeout=timeout, check=False
        )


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
        run=None,
        prepare=None,
        verify=None,
    ) -> None:
        self.image = image
        self.attempts = attempts
        self.timeout = timeout
        self.model_env = model_env if model_env is not None else _model_env()
        self._run = run or _docker_run
        self._prepare = prepare or prepare_package
        self._verify = verify or _verify_solved

    def solve(self, context: SolveContext) -> SolveResult:
        try:
            if not self.model_env:
                return SolveResult(status="error", error="missing model configuration")
            prepared = self._prepare(
                context.endpoints, context.team_token, context.workspace / "package"
            )
            api_url = _bridge_url(context.endpoints.web)
            for attempt in range(1, self.attempts + 1):
                workspace = context.workspace / f"attempt-{attempt}"
                shutil.copytree(prepared.workspace, workspace)
                rewrite_endpoint(workspace / "wg0.conf", "host.docker.internal")
                log_path = context.workspace / f"attempt-{attempt}.log"
                proc = self._run(
                    self.image,
                    workspace,
                    api_url,
                    prepared.agent_token,
                    self.model_env,
                    self.timeout,
                    log_path,
                )
                if proc.returncode == 0:
                    progress = self._verify(
                        context.endpoints, context.team_token, prepared.assignment_id
                    )
                    if progress.get("solved", 0) > 0:
                        return SolveResult(status="correct", score=progress.get("score", 0))
            return SolveResult(
                status="error", error=f"headless dsh did not solve within {self.attempts} attempts"
            )
        except Exception as exc:  # noqa: BLE001 - a failed solve is a result, not a crash
            return SolveResult(status="error", error=sanitize(str(exc)))
