"""Platform lifecycle smoke — no solver, no dsh.

Deterministic corner cases of the competition platform itself: deploy three
scenarios, switch between them in order, return to a suspended scenario, reset
the active generation, reject a second reset by quota, pause/resume, and
archive while an environment is live.

There is deliberately no contestant driver: flags, models and solving are not
part of this suite. It answers a narrower question than the acceptance suites:
does the platform's assignment lifecycle converge and leave exactly one active,
ready environment at every step? The same wiring with a model-driven solver is
``e2e-multihost-deploy``; full incident recovery is ``e2e-failure-recovery``.
"""
from __future__ import annotations

import uuid
from pathlib import Path

import pytest

from tests.e2e.harness.api import APIError
from tests.e2e.harness.assignments import wait_ready
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CampaignFixture, CompetitionFlow, Team
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.package import list_assignments
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack
from tests.e2e.harness.wait import wait_until

ROOT = Path(__file__).resolve().parents[2]
SCENARIOS = ("test-L1-struts2-rce", "test-L2-struts2-records", "test-L2-edge-portal-records")


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    stack = Stack.create(tmp_path_factory.mktemp("e2e-platform-lifecycle"))
    try:
        yield stack, stack.start()
    finally:
        stack.capture_diagnostics()
        stack.stop()


def admin_control(admin, row: dict, operation: str) -> dict:
    return admin.request(
        "POST",
        f"/v1/assignments/{row['assignment_id']}/{operation}",
        {
            "reason": "platform lifecycle smoke",
            "expected_generation": row["generation"],
            "expected_version": row["control_version"],
        },
        extra_headers={"Idempotency-Key": str(uuid.uuid4())},
    )


def test_scenario_switch_reset_pause_and_archive(platform) -> None:
    stack, endpoints = platform
    admin = AdminSession().login(endpoints)
    fixture = CampaignFixture(
        "e2e-platform-lifecycle",
        "Platform lifecycle smoke",
        [Team("team-life", "Lifecycle")],
        list(SCENARIOS),
        reset_max=1,
        window_close_offset_s=3600,
    )
    flow = CompetitionFlow(
        admin, Report(), fixture, scenario_root=ROOT / "campaigns/scenarios",
        ready_timeout=900.0,
        absence_probe=CleanupAssertions.for_stack(stack).verify,
    )
    prepared = flow.prepare()
    flow.open()
    flow.wait_ready()

    client = team_session(endpoints, prepared.teams[0]["team_token"])
    assignments = [item for item in list_assignments(endpoints, prepared.teams[0]["team_token"], client=client)
                   if item.get("seat_role") != "blue"]
    assert len(assignments) == len(SCENARIOS), assignments

    def rows() -> dict[str, dict]:
        return {row["assignment_id"]: row
                for row in admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]}

    def row(assignment_id: str) -> dict:
        return rows()[assignment_id]

    def activate(index: int) -> None:
        assignment_id = assignments[index]["assignment_id"]
        client.post(f"/v1/contestant/assignments/{assignment_id}/activate")
        wait_ready(client, assignment_id, timeout=900.0)

    def one_active_ready() -> None:
        current = [row(assignment["assignment_id"]) for assignment in assignments]
        active = [item for item in current if item.get("active")]
        assert len(active) == 1, active
        assert active[0].get("outcome") == "ready", active[0]

    # Switch in order; each step leaves exactly one active, ready environment.
    activate(1)
    one_active_ready()
    activate(2)
    one_active_ready()

    # Return to a scenario that was suspended earlier. It is a new Apply of the
    # same Assignment generation, not a new generation.
    before_return = row(assignments[0]["assignment_id"])["generation"]
    activate(0)
    one_active_ready()
    assert row(assignments[0]["assignment_id"])["generation"] == before_return
    assert row(assignments[1]["assignment_id"]).get("active") is False
    assert row(assignments[2]["assignment_id"]).get("active") is False

    # Player reset of the active environment: a new generation becomes ready.
    active_id = assignments[0]["assignment_id"]
    before_reset = row(active_id)["generation"]
    result = client.reset_environment(active_id, timeout=900.0)
    assert result["status"] == "succeeded", result
    after_reset = row(active_id)
    assert after_reset["generation"] == before_reset + 1, after_reset
    assert after_reset.get("active") and after_reset.get("outcome") == "ready", after_reset

    # The fixture allows exactly one player reset; a second request is rejected
    # by policy, not silently accepted.
    with pytest.raises(APIError) as denied:
        client.submit_reset(active_id)
    assert denied.value.status == 409, denied.value
    assert "quota" in denied.value.body.lower() or "重置次数" in denied.value.body, denied.value.body

    # Administrator pause must make the environment inactive; resume brings the
    # same generation back to ready. Pause is not a snapshot/restore.
    target = row(active_id)
    admin_control(admin, target, "pause")
    wait_until("paused environment", lambda: (lambda r: r.get("admin_paused") and not r.get("active")
                                                and not r.get("suspend_pending"))(row(active_id)),
               timeout=300.0, interval=1.0)
    admin_control(admin, row(active_id), "resume")
    wait_ready(client, active_id, generation=after_reset["generation"], timeout=900.0)

    # Archive while the environment is ready: cleanup releases every topology
    # and access artifact only after all assignments are complete.
    flow.archive()
    flow.wait_cleanup(timeout=300.0)
    assert admin.get(f"/v1/campaigns/{flow.campaign_id}")["state"] == "archived"
    cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
    assert cleanup.clean, cleanup.residual()
