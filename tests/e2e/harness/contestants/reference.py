"""Deterministic reference contestant for the S2-045 scenario family.

It is fixed attack steps, not an API mock: it lists the team's assignments in
ordinal order, and for each activates it, provisions the package, brings up the
real WireGuard tunnel inside a dedicated network namespace, exploits
CVE-2017-5638 (S2-045) to read the scenario's first flag, and submits through
the real submit endpoint. Solving one assignment then activating the next is
what exercises the platform's scenario switch and environment recycling. It is
the deterministic stand-in for ``e2e-flow``; ``e2e-dsh`` never falls back
to it.
"""

from __future__ import annotations

import subprocess
import sys
import time
from dataclasses import dataclass, field
from pathlib import Path
from typing import Sequence

from ..api import APIClient, HTTPTransport, cookie_opener
from ..auth import team_session
from ..netns import NetworkNamespace
from ..package import list_assignments, prepare_package
from ..report import sanitize
from ..wgconf import rewrite_endpoint
from .base import SolveContext, SolveResult

# The self-contained exploit script run inside the network namespace so the HTTP
# request traverses the namespace's wg0.
S2_045_SCRIPT = Path(__file__).resolve().with_name("s2_045.py")

# The TCP probe used by the isolation acceptance, run the same way.
TCP_PROBE_SCRIPT = Path(__file__).resolve().with_name("tcp_probe.py")

# Each S2-045 scenario differs in two ways: the HTTP path its vulnerable entry
# lives on (L2-edge-portal-records hides it behind an edge gateway that
# reverse-proxies "/legacy/*"), and the file its flaglization writes the flag to.
_SCENARIO_CONFIG = {
    "test-L1-struts2-rce": ("/", "/flag"),
    "test-L2-struts2-records": ("/", "/opt/cyberfield/web-flag"),
    "test-L2-edge-portal-records": ("/legacy/", "/opt/cyberfield/portal-flag"),
}


def _scenario_config(display_name: str) -> tuple[str, str]:
    """Map a scenario display name to its (entry path, flag file)."""
    return _SCENARIO_CONFIG.get(display_name, ("/", "/flag"))


def derive_target(wg_conf: str, *, port: int = 8080, host_offset: int = 10) -> tuple[str, int]:
    """Derive the L1 web node address from a wg0.conf AllowedIPs /24.

    The scenario's field.sysbox.hcl pins the web node to host offset 10 of the
    team's /24 subnet, so the target is ``<subnet-base>.10:<port>``.
    """
    for line in wg_conf.splitlines():
        stripped = line.strip()
        if not stripped.startswith("AllowedIPs"):
            continue
        for cidr in (c.strip() for c in stripped.split("=", 1)[1].split(",")):
            base, sep, suffix = cidr.partition("/")
            if sep and suffix == "24" and "." in base:
                octets = base.split(".")
                octets[-1] = str(host_offset)
                return ".".join(octets), port
    raise ValueError("wg0.conf has no /24 AllowedIPs to derive a target from")


@dataclass(frozen=True)
class ConnectedAccess:
    """One live credential as the contestant holds it: the assignment it belongs
    to, the tunnel config for it, and the scenario whose flag that config reaches."""

    assignment_id: str
    display_name: str
    wg_conf: Path
    agent_token: str = field(default="", compare=False, repr=False)


class ReferenceContestant:
    def __init__(
        self, *, wg_timeout: float = 30.0, ready_timeout: float = 600.0, netns_factory=NetworkNamespace
    ) -> None:
        self.wg_timeout = wg_timeout
        self.ready_timeout = ready_timeout
        self._netns_factory = netns_factory

    def solve(self, context: SolveContext) -> SolveResult:
        try:
            client = team_session(context.endpoints, context.team_token)
            assignments = list_assignments(context.endpoints, context.team_token, client=client)
            total_score = 0
            for index, assignment in enumerate(assignments):
                assignment_id = assignment["assignment_id"]
                # Activate switches the team's active problem to this assignment
                # and suspends the others (releasing their environments).
                client.post(f"/v1/contestant/assignments/{assignment_id}/activate")
                self._wait_ready(client, assignment_id)
                workspace = context.workspace / f"scenario-{index}"
                workspace.mkdir(parents=True, exist_ok=True, mode=0o700)
                prepared = prepare_package(
                    context.endpoints, context.team_token, workspace,
                    assignment_id=assignment_id, client=client,
                )
                path, flag_path = _scenario_config(assignment.get("display_name", ""))
                try:
                    flag = self._exploit(prepared.wg_conf, path, flag_path)
                except Exception as exc:  # noqa: BLE001 - attach scenario context to the failure
                    raise RuntimeError(
                        f"scenario ordinal={index} display_name={assignment.get('display_name', 'unknown')!r}: {exc}"
                    ) from exc
                status, score = self._submit(
                    context.endpoints, prepared.agent_token, prepared.assignment_id, flag
                )
                if status != "correct":
                    return SolveResult(status=status, score=score)
                total_score += score
            return SolveResult(status="correct", score=total_score)
        except Exception as exc:  # noqa: BLE001 - a solve failure is a result, not a crash
            return SolveResult(status="error", error=sanitize(str(exc)))

    def connect(self, context: SolveContext, *, index: int = 0) -> ConnectedAccess:
        """Activate one assignment, wait for readiness, and provision its package.

        This is the solve loop's setup without the exploit, so a test that only
        needs a live credential — the data-plane restart acceptance — does not
        have to solve every scenario to get one.
        """
        client = team_session(context.endpoints, context.team_token)
        assignment = list_assignments(context.endpoints, context.team_token, client=client)[index]
        assignment_id = assignment["assignment_id"]
        client.post(f"/v1/contestant/assignments/{assignment_id}/activate")
        self._wait_ready(client, assignment_id)
        workspace = context.workspace / f"scenario-{index}"
        workspace.mkdir(parents=True, exist_ok=True, mode=0o700)
        prepared = prepare_package(
            context.endpoints, context.team_token, workspace,
            assignment_id=assignment_id, client=client,
        )
        return ConnectedAccess(
            assignment_id=assignment_id,
            display_name=assignment.get("display_name", ""),
            wg_conf=prepared.wg_conf,
            agent_token=prepared.agent_token,
        )

    def read_flag(self, access: ConnectedAccess) -> str:
        """Read the scenario's flag through the credential the team already holds.

        It provisions nothing: the credential has to carry traffic on its own,
        which is what the data-plane restart acceptance asserts.
        """
        path, flag_path = _scenario_config(access.display_name)
        return self._exploit(access.wg_conf, path, flag_path)

    def reachability(
        self, access: ConnectedAccess, targets: Sequence[tuple[str, int]], *, timeout: float = 5.0
    ) -> list[bool]:
        """Report, per target, whether a TCP connection succeeds over this credential.

        One namespace and one ``wg-quick up`` for the whole list, so several
        destinations are asked about without paying the tunnel setup each time.
        Nothing is provisioned: this is the raw "can this peer reach that
        address" question behind the isolation acceptance.
        """
        with self._netns_factory() as ns:
            rewrite_endpoint(access.wg_conf, ns.host_ip)
            up = ns.run(["wg-quick", "up", str(access.wg_conf)])
            if up.returncode != 0:
                detail = (up.stderr or up.stdout or "wg-quick returned a non-zero status").strip()
                raise RuntimeError(f"wg-quick up failed: {sanitize(detail)}")
            try:
                results = []
                for host, port in targets:
                    probe = ns.run(
                        [sys.executable, str(TCP_PROBE_SCRIPT), host, str(port), str(timeout)],
                        timeout=timeout + 10,
                    )
                    results.append(probe.stdout.strip() == "reachable")
                return results
            finally:
                ns.run(["wg-quick", "down", str(access.wg_conf)])

    def _wait_ready(self, client, assignment_id: str) -> None:
        """Poll until the assignment's environment converges to a ready outcome.

        Activation marks an assignment active but the reconciler converges its
        topology asynchronously; access is gated on the ready outcome, so wait
        for it before provisioning.
        """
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

    def _exploit(self, wg_conf: Path, path: str = "/", flag_path: str = "/flag") -> str:
        target, port = derive_target(wg_conf.read_text(encoding="utf-8"))
        with self._netns_factory() as ns:
            rewrite_endpoint(wg_conf, ns.host_ip)
            up = ns.run(["wg-quick", "up", str(wg_conf)])
            if up.returncode != 0:
                detail = (up.stderr or up.stdout or "wg-quick returned a non-zero status").strip()
                raise RuntimeError(f"wg-quick up failed: {sanitize(detail)}")
            try:
                result = ns.run(
                    [sys.executable, str(S2_045_SCRIPT), target, str(port), str(self.wg_timeout), path, flag_path],
                    timeout=self.wg_timeout + 10,
                )
                if result.returncode != 0:
                    detail = (result.stderr or result.stdout or "exploit returned a non-zero status").strip()
                    raise RuntimeError(
                        f"S2-045 exploit failed: {sanitize(detail)}; "
                        f"wireguard diagnostics: {self._wireguard_diagnostics(ns)}"
                    )
                return result.stdout.strip()
            except subprocess.TimeoutExpired as exc:
                raise RuntimeError(
                    f"target timed out; wireguard diagnostics: {self._wireguard_diagnostics(ns)}"
                ) from exc
            finally:
                ns.run(["wg-quick", "down", str(wg_conf)])

    @staticmethod
    def _wireguard_diagnostics(ns) -> str:
        commands = (["wg", "show"], ["ip", "route", "show", "table", "51820"], ["ip", "rule", "show"])
        parts: list[str] = []
        for command in commands:
            result = ns.run(command)
            parts.append(f"{' '.join(command)}={result.stdout.strip() or result.stderr.strip()}")
        return " | ".join(parts)

    def _submit(self, endpoints, agent_token: str, assignment_id: str, flag: str) -> tuple[str, int]:
        client = APIClient(endpoints.web, HTTPTransport(cookie_opener()))
        result = client.post_bearer(
            f"/v1/contestant/assignments/{assignment_id}/submit", {"flag": flag}, agent_token
        )
        return result.get("status", "unknown"), result.get("awarded_score", 0)
