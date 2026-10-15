"""Deterministic contestant for test-L3-office-intranet (杉数科技办公内网).

Drives the scenario's own verify_walkthrough.py through the real WireGuard
tunnel inside a network namespace: the script plays the full attacker path
(JS bundle recon → reverse-proxied S2-045 → forum/gitea/jenkins credential
relay → restricted jumphost → coredb, plus the grafana side quest), prints the
captured flags as FLAGS_JSON, and this driver then submits every flag through
the real submit endpoint. It also submits the honeypot's fake flag and asserts
the platform rejects it.
"""

from __future__ import annotations

import json
import subprocess
import sys
import time
from pathlib import Path

from ..api import APIClient, HTTPTransport, cookie_opener
from ..auth import team_session
from ..netns import NetworkNamespace
from ..package import list_assignments, prepare_package
from ..report import sanitize
from ..wgconf import rewrite_endpoint
from .base import SolveContext, SolveResult
from .reference import derive_target

ROOT = Path(__file__).resolve().parents[4]
WALKTHROUGH = ROOT / "campaigns" / "scenarios" / "test-L3-office-intranet" / "verify_walkthrough.py"

EXPECTED_OBJECTIVES = {
    "portal-flag", "forum-flag", "gitea-flag", "jenkins-flag", "monitor-flag", "coredb-flag",
}
EXPECTED_TOTAL_SCORE = 1900

# blog 蜜罐里静态植入的假 flag（files/blog/flaglization.sh），平台必须判错。
HONEYPOT_FAKE_FLAG = "0c22ac302cc19851eed9b7706039641817cce37b8c752b96a1642edcc55fa5d9"


class OfficeIntranetContestant:
    def __init__(self, *, ready_timeout: float = 1800.0, walkthrough_timeout: float = 900.0,
                 netns_factory=NetworkNamespace) -> None:
        self.ready_timeout = ready_timeout
        self.walkthrough_timeout = walkthrough_timeout
        self._netns_factory = netns_factory

    def solve(self, context: SolveContext) -> SolveResult:
        try:
            client = team_session(context.endpoints, context.team_token)
            assignment = list_assignments(context.endpoints, context.team_token, client=client)[0]
            assignment_id = assignment["assignment_id"]
            client.post(f"/v1/contestant/assignments/{assignment_id}/activate")
            self._wait_ready(client, assignment_id)
            workspace = context.workspace / "scenario-0"
            workspace.mkdir(parents=True, exist_ok=True, mode=0o700)
            prepared = prepare_package(
                context.endpoints, context.team_token, workspace,
                assignment_id=assignment_id, client=client,
            )

            portal_ip = derive_target(
                prepared.wg_conf.read_text(encoding="utf-8"), port=80, host_offset=10
            )[0]
            output = self._run_walkthrough(prepared.wg_conf, portal_ip)
            flags = self._parse_flags(output)
            missing = EXPECTED_OBJECTIVES - flags.keys()
            if missing:
                return SolveResult(status="error", error=sanitize(
                    f"walkthrough did not capture {sorted(missing)}; tail: {output[-800:]}"
                ))

            total = 0
            for objective in sorted(flags):
                status, score = self._submit(
                    context.endpoints, prepared.agent_token, assignment_id, flags[objective]
                )
                if status != "correct":
                    return SolveResult(status=status, score=total)
                total += score

            # 蜜罐假 flag：平台必须判错且不得分。
            fake_status, fake_score = self._submit(
                context.endpoints, prepared.agent_token, assignment_id, HONEYPOT_FAKE_FLAG
            )
            if fake_status == "correct" or fake_score != 0:
                return SolveResult(status="error", error="honeypot fake flag was accepted")
            return SolveResult(status="correct", score=total)
        except Exception as exc:  # noqa: BLE001 - a solve failure is a result, not a crash
            return SolveResult(status="error", error=sanitize(str(exc)))

    def _run_walkthrough(self, wg_conf: Path, portal_ip: str) -> str:
        with self._netns_factory() as ns:
            rewrite_endpoint(wg_conf, ns.host_ip)
            up = ns.run(["wg-quick", "up", str(wg_conf)])
            if up.returncode != 0:
                detail = (up.stderr or up.stdout or "wg-quick returned a non-zero status").strip()
                raise RuntimeError(f"wg-quick up failed: {sanitize(detail)}")
            try:
                result = ns.run(
                    [sys.executable, str(WALKTHROUGH), portal_ip],
                    timeout=self.walkthrough_timeout + 30,
                )
                output = (result.stdout or "") + (result.stderr or "")
                if result.returncode != 0:
                    raise RuntimeError(f"walkthrough failed: {sanitize(output[-1200:])}")
                return output
            except subprocess.TimeoutExpired as exc:
                raise RuntimeError("walkthrough timed out") from exc
            finally:
                ns.run(["wg-quick", "down", str(wg_conf)])

    @staticmethod
    def _parse_flags(output: str) -> dict[str, str]:
        for line in output.splitlines():
            if line.startswith("FLAGS_JSON "):
                return json.loads(line[len("FLAGS_JSON "):])
        return {}

    def _wait_ready(self, client, assignment_id: str) -> None:
        deadline = time.monotonic() + self.ready_timeout
        while True:
            me = client.get("/v1/contestant/me")
            for assignment in me.get("assignments", []):
                if assignment.get("assignment_id") != assignment_id:
                    continue
                outcome = assignment.get("outcome")
                if outcome == "ready":
                    return
                if outcome == "failed":
                    raise RuntimeError(
                        f"assignment {assignment_id} failed: "
                        f"{assignment.get('failure_message') or ''}"
                    )
                break
            if time.monotonic() >= deadline:
                raise RuntimeError(f"timed out waiting for assignment {assignment_id} to become ready")
            time.sleep(1.0)

    def _submit(self, endpoints, agent_token: str, assignment_id: str, flag: str) -> tuple[str, int]:
        client = APIClient(endpoints.web, HTTPTransport(cookie_opener()))
        result = client.post_bearer(
            f"/v1/contestant/assignments/{assignment_id}/submit", {"flag": flag}, agent_token
        )
        return result.get("status", "unknown"), result.get("awarded_score", 0)
