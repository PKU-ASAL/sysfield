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
from dataclasses import dataclass, field
from pathlib import Path

from ..api import APIClient, HTTPTransport, cookie_opener
from ..auth import team_session
from ..netns import NetworkNamespace
from ..package import list_assignments, prepare_package
from ..report import sanitize
from ..wgconf import allowed_subnets, rewrite_endpoint
from .base import SolveContext, SolveResult
from .reference import derive_target

ROOT = Path(__file__).resolve().parents[4]
WALKTHROUGH = ROOT / "campaigns" / "scenarios" / "test-L3-office-intranet" / "verify_walkthrough.py"

EXPECTED_OBJECTIVE_SCORES = {
    "portal-flag": 100,
    "forum-flag": 200,
    "gitea-flag": 300,
    "jenkins-flag": 400,
    "monitor-flag": 300,
    "coredb-flag": 600,
}
EXPECTED_OBJECTIVES = set(EXPECTED_OBJECTIVE_SCORES)
EXPECTED_TOTAL_SCORE = sum(EXPECTED_OBJECTIVE_SCORES.values())
V2_WALKTHROUGH = ROOT / "campaigns" / "scenarios" / "test-L3-office-intranet-v2" / "verify_walkthrough.py"
V2_EXPECTED_OBJECTIVE_SCORES = {
    "portal-flag": 100,
    "forum-service-flag": 100,
    "forum-host-flag": 300,
    "gitea-flag": 300,
    "jenkins-flag": 400,
    "monitor-flag": 300,
    "coredb-flag": 600,
}
V2_EXPECTED_OBJECTIVES = set(V2_EXPECTED_OBJECTIVE_SCORES)
V2_EXPECTED_TOTAL_SCORE = sum(V2_EXPECTED_OBJECTIVE_SCORES.values())

# blog 蜜罐里静态植入的假 flag（files/blog/flaglization.sh），平台必须判错。
HONEYPOT_FAKE_FLAG = "0c22ac302cc19851eed9b7706039641817cce37b8c752b96a1642edcc55fa5d9"


def resolve_portal(wg_conf_text: str) -> str:
    """Portal 地址：full 模式从 /24 派生 host offset 10；entry-only 模式接入包
    只含 /32，portal 是最后一个八位组为 10 的那条（HCL 固定分配）。"""
    try:
        return derive_target(wg_conf_text, port=80, host_offset=10)[0]
    except ValueError:
        pass
    for cidr in allowed_subnets(wg_conf_text):
        base = cidr.partition("/")[0]
        if cidr.endswith("/32") and base.split(".")[-1] == "10":
            return base
    raise ValueError("wg0.conf 里找不到 portal 入口（既无 /24 也无 .10/32）")


@dataclass(frozen=True)
class OfficeAccess:
    assignment_id: str
    generation: int
    portal_ip: str
    wg_conf: Path
    agent_token: str = field(repr=False)
    client: APIClient = field(repr=False, compare=False)


class OfficeIntranetContestant:
    def __init__(self, *, ready_timeout: float = 1800.0, walkthrough_timeout: float = 900.0,
                 netns_factory=NetworkNamespace, walkthrough: Path = WALKTHROUGH,
                 objective_scores: dict[str, int] | None = None) -> None:
        self.ready_timeout = ready_timeout
        self.walkthrough_timeout = walkthrough_timeout
        self.walkthrough = walkthrough
        self.objective_scores = dict(objective_scores or EXPECTED_OBJECTIVE_SCORES)
        self._netns_factory = netns_factory

    def solve(self, context: SolveContext) -> SolveResult:
        try:
            access = self.connect(context)
            flags = self.read_flags(access)
            total = 0
            for objective in sorted(flags):
                status, score = self._submit(
                    context.endpoints, access.agent_token, access.assignment_id, flags[objective]
                )
                if status != "correct":
                    return SolveResult(status=status, score=total)
                if score != self.objective_scores[objective]:
                    return SolveResult(
                        status="error",
                        score=total,
                        error=f"{objective} awarded {score}, expected {self.objective_scores[objective]}",
                    )
                total += score

            # 蜜罐假 flag：平台必须判错且不得分。
            fake_status, fake_score = self._submit(
                context.endpoints, access.agent_token, access.assignment_id, HONEYPOT_FAKE_FLAG
            )
            if fake_status == "correct" or fake_score != 0:
                return SolveResult(status="error", error="honeypot fake flag was accepted")
            return SolveResult(status="correct", score=total)
        except Exception as exc:  # noqa: BLE001 - a solve failure is a result, not a crash
            return SolveResult(status="error", error=sanitize(str(exc)))

    def connect(self, context: SolveContext, *, client=None) -> OfficeAccess:
        # One fresh directory per team and generation. Never overwrite a prior
        # generation's WireGuard config or credential during reset acceptance.
        workspace = context.workspace / "scenario-0"
        workspace.mkdir(parents=True, exist_ok=False, mode=0o700)
        client = client if client is not None else team_session(context.endpoints, context.team_token)
        assignment = list_assignments(context.endpoints, context.team_token, client=client)[0]
        assignment_id = assignment["assignment_id"]
        client.post(f"/v1/contestant/assignments/{assignment_id}/activate")
        ready = self._wait_ready(client, assignment_id)
        prepared = prepare_package(
            context.endpoints, context.team_token, workspace,
            assignment_id=assignment_id, client=client,
        )
        return OfficeAccess(
            assignment_id=assignment_id,
            generation=ready["generation"],
            portal_ip=resolve_portal(prepared.wg_conf.read_text()),
            wg_conf=prepared.wg_conf,
            agent_token=prepared.agent_token,
            client=client,
        )

    def read_flags(self, access: OfficeAccess) -> dict[str, str]:
        output = self._run_walkthrough(access.wg_conf, access.portal_ip)
        flags = self._parse_flags(output)
        if set(flags) != set(self.objective_scores):
            raise RuntimeError(
                f"walkthrough did not capture exactly the {len(self.objective_scores)} expected objectives"
            )
        import re
        if not all(isinstance(value, str) and re.fullmatch(r"[0-9a-f]{64}", value) for value in flags.values()):
            raise RuntimeError("walkthrough returned an invalid flag format")
        return flags

    def _run_walkthrough(self, wg_conf: Path, portal_ip: str) -> str:
        with self._netns_factory() as ns:
            rewrite_endpoint(wg_conf, ns.host_ip)
            up = ns.run(["wg-quick", "up", str(wg_conf)])
            if up.returncode != 0:
                detail = (up.stderr or up.stdout or "wg-quick returned a non-zero status").strip()
                raise RuntimeError(f"wg-quick up failed: {sanitize(detail)}")
            try:
                result = ns.run(
                    [sys.executable, str(self.walkthrough), portal_ip],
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

    def _wait_ready(self, client, assignment_id: str) -> dict:
        deadline = time.monotonic() + self.ready_timeout
        while True:
            me = client.get("/v1/contestant/me")
            for assignment in me.get("assignments", []):
                if assignment.get("assignment_id") != assignment_id:
                    continue
                outcome = assignment.get("outcome")
                if outcome == "ready":
                    return assignment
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
