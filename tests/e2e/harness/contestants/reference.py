"""Deterministic reference contestant for the L1 Struts2 S2-045 scenario.

This is fixed attack steps, not an API mock: it provisions the package through
the real contestant endpoints, brings up the real WireGuard tunnel inside a
dedicated network namespace, exploits CVE-2017-5638 (S2-045) to read ``/flag``,
and submits through the real submit endpoint with an assignment-scoped
credential. It is the deterministic stand-in for ``e2e-allinone``; ``e2e-dsh``
never falls back to it.
"""

from __future__ import annotations

import subprocess
import sys
from pathlib import Path

from ..api import APIClient, HTTPTransport, cookie_opener
from ..netns import NetworkNamespace
from ..package import prepare_package
from ..report import sanitize
from ..wgconf import rewrite_endpoint
from .base import SolveContext, SolveResult

# The self-contained exploit script run inside the network namespace so the HTTP
# request traverses the namespace's wg0.
S2_045_SCRIPT = Path(__file__).resolve().with_name("s2_045.py")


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


class ReferenceContestant:
    def __init__(self, *, wg_timeout: float = 30.0, netns_factory=NetworkNamespace) -> None:
        self.wg_timeout = wg_timeout
        self._netns_factory = netns_factory

    def solve(self, context: SolveContext) -> SolveResult:
        try:
            prepared = prepare_package(context.endpoints, context.team_token, context.workspace)
            flag = self._exploit(prepared.wg_conf)
            status, score = self._submit(
                context.endpoints, prepared.agent_token, prepared.assignment_id, flag
            )
            return SolveResult(status=status, score=score)
        except Exception as exc:  # noqa: BLE001 - a solve failure is a result, not a crash
            return SolveResult(status="error", error=sanitize(str(exc)))

    def _exploit(self, wg_conf: Path) -> str:
        target, port = derive_target(wg_conf.read_text(encoding="utf-8"))
        with self._netns_factory() as ns:
            rewrite_endpoint(wg_conf, ns.host_ip)
            up = ns.run(["wg-quick", "up", str(wg_conf)])
            if up.returncode != 0:
                detail = (up.stderr or up.stdout or "wg-quick returned a non-zero status").strip()
                raise RuntimeError(f"wg-quick up failed: {sanitize(detail)}")
            try:
                result = ns.run(
                    [sys.executable, str(S2_045_SCRIPT), target, str(port), str(self.wg_timeout)],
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
