"""Multi-worker lifecycle corners — no dsh.

The deployment fixture from ``test_multihost_deploy`` is reused, but the
contestant is the deterministic reference exploit: three teams, three scenarios
and two workers. This suite covers the combinations production actually hits:

1. deploy and switch every team through all three scenarios on the workers;
2. switch back to an already-solved scenario and resubmit its flag (duplicate,
   no second award);
3. reset the active generation, reject the old flag, accept the newly derived
   flag, and keep the award-once rule across generations;
4. read telemetry for the new generation through the blue observer (export and
   online view), and confirm it is generation-scoped;
5. administrator pause/resume keeps the generation and returns to ready;
6. archive while the environment is live and clean both workers.

It is deliberately not an acceptance run: ``e2e-multihost-deploy`` with dsh is.
The helpers are imported from the deploy suite until the test support modules
are extracted.
"""
from __future__ import annotations

import tempfile
import time
from pathlib import Path

from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.contestants.reference import _scenario_config
from tests.e2e.harness.export import export_snapshot, export_status
from tests.e2e.harness.netns import NetworkNamespace
from tests.e2e.harness.observability import gateway_events
from tests.e2e.harness.package import list_assignments, prepare_package
from tests.e2e.harness.report import Report
from tests.e2e.harness.wait import wait_until
from tests.e2e.harness.wgconf import rewrite_endpoint
from tests.e2e.test_multihost_deploy import (  # noqa: F401 - shared lab fixture
    EXPLOIT,
    FIXTURE,
    ROOT,
    observer_ring,
    placement_entries,
    platform,
    solve_guest_team,
    wait_assignment_ready,
)


def read_flag(team: dict, index: int, assignment_id: str, endpoints, stack, admin, campaign_id: str,
              workspace: Path, link_index: int) -> tuple[str, str]:
    """Read the current generation's flag and mint an agent token, no submit."""
    client = team_session(endpoints, team["team_token"])
    package = prepare_package(endpoints, team["team_token"], workspace, assignment_id=assignment_id, client=client)
    rows = {row["assignment_id"]: row for row in
            admin.get(f"/v1/campaigns/{campaign_id}/assignments")["assignments"]}
    topology = rows[assignment_id]["topology_name"]
    guest = stack.lab.guests[stack.placement(topology)]
    nodes = admin.get(f"/v1/assignments/{assignment_id}")["topology"]["nodes"]
    address = next((node["address"].split("/")[0] for node in nodes
                    if node["address"].split("/")[0].endswith(".10")),
                   nodes[0]["address"].split("/")[0])
    display = next(item.get("display_name", "") for item in
                   list_assignments(endpoints, team["team_token"], client=client)
                   if item["assignment_id"] == assignment_id)
    path, flag_path = _scenario_config(display)
    remote = f"/tmp/wg{link_index}.conf"
    script = f"/tmp/sysfield-lifecycle-exploit-{link_index}.py"
    with NetworkNamespace(link_index=link_index, runner=guest.root_runner()) as namespace:
        rewrite_endpoint(package.wg_conf, namespace.host_ip)
        guest.write(remote, package.wg_conf.read_bytes())
        try:
            up = namespace.run(["wg-quick", "up", remote])
            assert up.returncode == 0, up.stderr
            guest.write(script, EXPLOIT.read_bytes())
            for _ in range(3):
                hit = namespace.run(["python3", script, address, "8080", "30", path, flag_path], timeout=45)
                if hit.returncode == 0:
                    return hit.stdout.strip(), package.agent_token
                time.sleep(5)
            raise AssertionError(hit.stderr)
        finally:
            namespace.run(["wg-quick", "down", remote])
            guest.run(f"sudo rm -f {remote} {script}", check=False)


def submit(endpoints, agent_token: str, assignment_id: str, flag: str) -> dict:
    return APIClient(endpoints.web, HTTPTransport(cookie_opener())).post_bearer(
        f"/v1/contestant/assignments/{assignment_id}/submit", {"flag": flag}, agent_token)


def control(admin, row: dict, operation: str, key: str) -> dict:
    return admin.request(
        "POST", f"/v1/assignments/{row['assignment_id']}/{operation}",
        {"reason": "multi-worker lifecycle corner", "expected_generation": row["generation"],
         "expected_version": row["control_version"]},
        extra_headers={"Idempotency-Key": key})


def test_multi_worker_lifecycle_corners(platform) -> None:
    stack, endpoints, evidence = platform
    admin = AdminSession().login(endpoints)
    flow = CompetitionFlow(admin, Report(), load_fixture(FIXTURE),
                           scenario_root=ROOT / "campaigns/scenarios", ready_timeout=900.0,
                           absence_probe=stack.cleanup_assertions().verify)
    prepared = flow.prepare()
    team_ids = [team["team_id"] for team in prepared.teams]
    observer_of = observer_ring(admin, flow.campaign_id, team_ids)
    flow.open()
    flow.wait_ready()
    sessions = {team["team_id"]: team_session(endpoints, team["team_token"]) for team in prepared.teams}

    with tempfile.TemporaryDirectory(prefix="sysfield-lifecycle-") as raw:
        # Serial on purpose: three concurrent guest exploits on two workers
        # make transient WireGuard/namespace failures look like product failures.
        results = {}
        for index, team in enumerate(prepared.teams):
            results[team["team_id"]] = solve_guest_team(
                team, index, endpoints, stack, admin, flow.campaign_id,
                Path(raw) / f"team-{index}")
        assert all(result.solved for result in results.values()), results

        # Switch team zero back to its first scenario. The environment is
        # recreated under the same Assignment generation and the old flag is
        # still the current flag; resubmitting it is a duplicate, not a new award.
        team = prepared.teams[0]
        own = [item for item in list_assignments(endpoints, team["team_token"], client=sessions[team["team_id"]])
               if item.get("seat_role") != "blue"]
        sessions[team["team_id"]].post(f"/v1/contestant/assignments/{own[0]['assignment_id']}/activate")
        wait_assignment_ready(sessions[team["team_id"]], own[0]["assignment_id"])
        old_flag, old_token = read_flag(team, 0, own[0]["assignment_id"], endpoints, stack, admin,
                                        flow.campaign_id, Path(raw) / "flag-before", 60)
        duplicate = submit(endpoints, old_token, own[0]["assignment_id"], old_flag)
        assert duplicate["status"] in ("duplicate", "already_solved", "correct") and duplicate["score_delta"] == 0, duplicate

        def rows() -> dict[str, dict]:
            return {row["assignment_id"]: row for row in
                    admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]}

        # Telemetry before reset: the blue observer can export the committed
        # generation-0 archive; it must remain readable after the reset.
        observer = sessions[observer_of[team["team_id"]]]
        wait_until("generation-0 export", lambda: export_status(observer, own[0]["assignment_id"], generation=0) == 200,
                   timeout=180.0, interval=5.0)
        exported_before, checkpoint_before = export_snapshot(observer, own[0]["assignment_id"], generation=0)
        assert checkpoint_before["complete"] and exported_before, checkpoint_before

        before = rows()[own[0]["assignment_id"]]
        reset = sessions[team["team_id"]].reset_environment(own[0]["assignment_id"], timeout=900.0)
        assert reset["status"] == "succeeded", reset
        after = rows()[own[0]["assignment_id"]]
        assert after["generation"] == before["generation"] + 1 and after.get("outcome") == "ready", after

        telemetry_started = time.time_ns()
        new_flag, new_token = read_flag(team, 0, own[0]["assignment_id"], endpoints, stack, admin,
                                        flow.campaign_id, Path(raw) / "flag-after", 61)
        assert new_flag != old_flag, (new_flag, old_flag)
        stale = submit(endpoints, new_token, own[0]["assignment_id"], old_flag)
        assert stale["status"] != "correct" and stale["score_delta"] == 0, stale
        fresh = submit(endpoints, new_token, own[0]["assignment_id"], new_flag)
        assert fresh["status"] in ("correct", "already_solved") and fresh["score_delta"] == 0, fresh

        # Telemetry for the new generation: the blue observer can export the
        # committed archive and read the online view for the new generation.
        assignment_id = own[0]["assignment_id"]
        assert export_status(observer, assignment_id, generation=0) == 200, "the reset must retain the old archive"
        wait_until("new generation export", lambda: export_status(observer, assignment_id, generation=after["generation"]) == 200,
                   timeout=180.0, interval=5.0)
        exported, checkpoint = export_snapshot(observer, assignment_id, generation=after["generation"])
        assert checkpoint["complete"] and exported, checkpoint

        current = rows()[assignment_id]
        topology = current["topology_name"]

        def visible():
            streams = gateway_events(observer, assignment_id, telemetry_started)["data"]["result"]
            return streams or None

        streams = wait_until("new generation online view", visible, timeout=180.0, interval=5.0)
        assert all(stream["stream"]["topology"] == topology for stream in streams), streams

        # Pause/resume does not advance the generation.
        control(admin, current, "pause", "lifecycle-pause")
        wait_until("paused", lambda: (lambda r: r.get("admin_paused") and not r.get("active")
                                           and not r.get("suspend_pending"))(rows()[assignment_id]),
                   timeout=300.0, interval=1.0)
        control(admin, rows()[assignment_id], "resume", "lifecycle-resume")
        wait_assignment_ready(sessions[team["team_id"]], assignment_id,
                              timeout=900.0)
        assert rows()[assignment_id]["generation"] == after["generation"]

        flow.archive()
        flow.wait_cleanup(timeout=300.0)
        cleanup = stack.cleanup_assertions().verify(flow.campaign_id)
        assert cleanup.clean, cleanup.residual()
        evidence.passed("lifecycle_corners")
