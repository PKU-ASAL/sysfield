"""Firecracker VM acceptance — the ``e2e-vm`` suite.

Deploys an isolated platform stack with the Firecracker overlay, drives the
admin lifecycle, and asserts the VM-specific properties: concurrent VM
readiness and inventory, guest SSH closure, WireGuard access and flag
extraction, cross-team denial, reset to a fresh VM generation with flag
re-injection, and cleanup. It requires ``/dev/kvm``, a recorded Firecracker
binary, and the L1 rootfs artifact; it runs in an isolated environment
(``make test SUITE=e2e-vm``), not against an already-running platform.
"""

from __future__ import annotations
from tests.e2e.harness.cleanup import CleanupAssertions

import os
import re
import tempfile
import time
from pathlib import Path

import pytest

from tests.e2e.harness.api import APIError, APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CampaignFixture, CompetitionFlow, Team
from tests.e2e.harness.netns import NetworkNamespace
from tests.e2e.harness.package import prepare_package
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack
from tests.e2e.harness.wgconf import rewrite_endpoint, widen_allowed_ips

ROOT = Path(__file__).resolve().parents[2]
SCENARIO_ROOT = ROOT / "campaigns" / "scenarios"

# One scenario, two teams. Each generation injects a new deterministic flag;
# resetting never reopens an already-awarded objective.
VM_FIXTURE = CampaignFixture(
    campaign_id="vm-l1",
    name="L1 Firecracker verification",
    teams=[Team("team-a", "Team A"), Team("team-b", "Team B")],
    scenarios=["L1-firecracker-web"],
)


@pytest.fixture(scope="module")
def vm_platform(tmp_path_factory):
    artifact = tmp_path_factory.mktemp("e2e-vm")
    stack = Stack.create(artifact, vm=True)
    try:
        endpoints = stack.start()
        yield stack, endpoints
    finally:
        stack.capture_diagnostics()
        stack.stop()


def _tunnel_flag(wg_conf: Path, address: str, *, other_address: str | None = None) -> str:
    """Connect via WireGuard to the guest and extract its flag.

    Asserts the tunnel carries the team's own traffic, the guest health endpoint
    answers, guest SSH is closed, and the flag is a 64-hex canary. With
    ``other_address``, also asserts the peer cannot reach another team's guest:
    the data plane's server-side scope has to refuse the widened destination.
    """
    if other_address:
        widen_allowed_ips(wg_conf, [other_address + "/32"])
    with NetworkNamespace() as ns:
        rewrite_endpoint(wg_conf, ns.host_ip)
        up = ns.run(["wg-quick", "up", str(wg_conf)])
        if up.returncode != 0:
            raise RuntimeError(f"wg-quick up failed: {(up.stderr or up.stdout).strip()}")
        try:
            route = ns.run(["ip", "-4", "route", "get", address], check=True).stdout
            assert " dev wg0 " in " " + route + " ", route

            health = ns.run(["curl", "-fsS", "--max-time", "5", f"http://{address}:8080/healthz"])
            assert health.returncode == 0 and health.stdout.strip() == "ok", health.stderr

            # The Firecracker guest must not expose SSH to a contestant.
            ssh = ns.run(
                ["python3", "-c",
                 "import socket,sys; s=socket.socket(); s.settimeout(2); sys.exit(0 if s.connect_ex((sys.argv[1],22))==0 else 1)",
                 address]
            )
            assert ssh.returncode != 0, "contestant can reach the guest SSH port"

            flag = ns.run(["curl", "-fsS", "--max-time", "5",
                           f"http://{address}:8080/api/export?name=..%2Fflag"])
            assert flag.returncode == 0 and re.fullmatch(r"[0-9a-f]{64}", flag.stdout.strip()), flag.stderr

            if other_address:
                blocked = ns.run(["curl", "-fsS", "--connect-timeout", "2", "--max-time", "3",
                                  f"http://{other_address}:8080/healthz"])
                assert blocked.returncode != 0, "cross-team destination unexpectedly reachable"
            return flag.stdout.strip()
        finally:
            ns.run(["wg-quick", "down", str(wg_conf)])


def _submit(client: APIClient, assignment_id: str, agent_token: str, flag: str) -> str:
    result = client.post_bearer(
        f"/v1/contestant/assignments/{assignment_id}/submit", {"flag": flag}, agent_token
    )
    if result.get("status") in ("incorrect", "already_solved"):
        assert result["score_delta"] == 0, result
    return result.get("status", "unknown")


def _vm_node(admin: APIClient, assignment_id: str, *, timeout: float = 180.0) -> dict:
    """Poll until the assignment reports one ready Firecracker node.

    The reconcile loop marks an assignment ready before the Sysbox resource
    inventory has finished reflecting the freshly-booted VM, so the resource
    view can return 502 for a brief window after convergence.
    """
    deadline = time.monotonic() + timeout
    last = ""
    while time.monotonic() < deadline:
        try:
            inventory = admin.get(f"/v1/assignments/{assignment_id}/resources")
        except APIError as exc:
            last = str(exc)
            time.sleep(2)
            continue
        nodes = inventory["nodes"]
        if len(nodes) == 1 and nodes[0]["provider"] == "firecracker" and nodes[0]["external_id"] and nodes[0]["status"] == "ready":
            return nodes[0]
        last = f"inventory incomplete: {inventory}"
        time.sleep(2)
    raise AssertionError(f"VM inventory did not become ready within {timeout:g}s; last: {last}")


def test_firecracker_l1_full_flow(vm_platform, request) -> None:
    stack, endpoints = vm_platform
    report = Report()
    admin = AdminSession().login(endpoints)
    flow = CompetitionFlow(admin, report, VM_FIXTURE, scenario_root=SCENARIO_ROOT, absence_probe=CleanupAssertions.for_stack(stack).verify)
    request.addfinalizer(flow.best_effort_cleanup)

    prepared = flow.prepare()
    flow.open()
    assignments = flow.wait_ready()

    # Concurrent VMs are ready with real Firecracker inventory, one per team.
    by_team: dict[str, dict] = {}
    for row in assignments:
        detail = admin.get(f"/v1/assignments/{row['assignment_id']}")
        node = _vm_node(admin, row["assignment_id"])
        by_team[row["team_id"]] = {
            "assignment_id": row["assignment_id"],
            "address": detail["topology"]["nodes"][0]["address"].split("/")[0],
            "external_id": node["external_id"],
        }

    team_a, team_b = prepared.teams[0], prepared.teams[1]
    assert by_team[team_a["team_id"]]["address"] != by_team[team_b["team_id"]]["address"]
    assert by_team[team_a["team_id"]]["external_id"] != by_team[team_b["team_id"]]["external_id"]

    clients = {team["team_id"]: team_session(endpoints, team["team_token"]) for team in prepared.teams}
    submit = APIClient(endpoints.web, HTTPTransport(cookie_opener()))

    # Contestant access: extract each team's flag through the real tunnel, and
    # assert cross-team destination denial along the way.
    packages: dict[str, object] = {}
    flags: dict[str, str] = {}
    with tempfile.TemporaryDirectory(prefix="cyberfield-e2e-vm-") as raw:
        workspace = Path(raw)
        for team in prepared.teams:
            entry = by_team[team["team_id"]]
            packages[team["team_id"]] = prepare_package(
                endpoints, team["team_token"], workspace / team["team_id"],
                assignment_id=entry["assignment_id"], client=clients[team["team_id"]],
            )
        for team in prepared.teams:
            entry = by_team[team["team_id"]]
            other = team_b if team is team_a else team_a
            flags[team["team_id"]] = _tunnel_flag(
                packages[team["team_id"]].wg_conf, entry["address"],
                other_address=by_team[other["team_id"]]["address"],
            )
    assert flags[team_a["team_id"]] != flags[team_b["team_id"]], "team flags are not unique"

    # Scoring: own flag accepted, cross-team flag rejected.
    for team in prepared.teams:
        other = team_b if team is team_a else team_a
        assert _submit(submit, packages[other["team_id"]].assignment_id,
                       packages[other["team_id"]].agent_token, flags[team["team_id"]]) == "incorrect"
        assert _submit(submit, packages[team["team_id"]].assignment_id,
                       packages[team["team_id"]].agent_token, flags[team["team_id"]]) == "correct"

    standings = admin.get("/v1/scoreboard")["standings"]
    for team in prepared.teams:
        rows = [r for r in standings if r.get("campaign_id") == flow.campaign_id and r.get("name", "").endswith(team["team_id"])]
        assert rows and rows[0]["score"] == 100, standings

    # Reset team-a: a fresh VM generation, clean disk and rotated flag.
    a_entry = by_team[team_a["team_id"]]
    admin.reset_environment(a_entry["assignment_id"])
    deadline = time.monotonic() + 300
    new_entry = None
    while time.monotonic() < deadline:
        rows = [r for r in admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]
                if r["team_id"] == team_a["team_id"]]
        if rows and rows[0].get("topology_name", "").endswith("-g1") and rows[0].get("outcome") == "ready":
            detail = admin.get(f"/v1/assignments/{a_entry['assignment_id']}")
            node = _vm_node(admin, a_entry["assignment_id"])
            new_entry = {
                "address": detail["topology"]["nodes"][0]["address"].split("/")[0],
                "external_id": node["external_id"],
            }
            break
        time.sleep(2)
    assert new_entry is not None, "reset did not converge to a ready new generation"
    assert new_entry["address"] != a_entry["address"], "reset reused the VM address"
    assert new_entry["external_id"] != a_entry["external_id"], "reset reused the VM instance"

    with tempfile.TemporaryDirectory(prefix="cyberfield-e2e-vm-reset-") as raw:
        re_prepared = prepare_package(
            endpoints, team_a["team_token"], Path(raw),
            assignment_id=a_entry["assignment_id"], client=clients[team_a["team_id"]],
        )
        flag_again = _tunnel_flag(re_prepared.wg_conf, new_entry["address"])
    assert flag_again != flags[team_a["team_id"]], "reset did not rotate flag"
    assert _submit(submit, re_prepared.assignment_id, re_prepared.agent_token,
                   flags[team_a["team_id"]]) == "incorrect"
    assert _submit(submit, re_prepared.assignment_id, re_prepared.agent_token,
                   flag_again) == "already_solved"

    flow.archive()
    flow.wait_cleanup()
