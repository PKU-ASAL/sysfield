"""Office intranet v2 pause/resume preserves flags and scores but rotates access."""

from __future__ import annotations

from pathlib import Path

import pytest

from tests.e2e.harness.assignments import submit_flag_via_endpoints
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.office_intranet import (
    V2_EXPECTED_OBJECTIVE_SCORES,
    V2_EXPECTED_TOTAL_SCORE,
    V2_WALKTHROUGH,
    OfficeIntranetContestant,
)
from tests.e2e.harness.contestants.reference import ReferenceContestant
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack
from tests.e2e.test_admin_environment_control import containers, control, wait

ROOT = Path(__file__).resolve().parents[2]
SCENARIO_ROOT = ROOT / "campaigns" / "scenarios"
FIXTURE_PATH = Path(__file__).resolve().parent / "fixtures" / "campaign-office-intranet-v2.yaml"


def test_office_intranet_v2_pause_resume(request, tmp_path) -> None:
    stack = Stack.create(tmp_path / "stack")
    assert stack.reconcile_workers >= 2
    flow = None
    try:
        endpoints = stack.start()
        admin = AdminSession().login(endpoints)
        flow = CompetitionFlow(
            admin, Report(), load_fixture(FIXTURE_PATH), scenario_root=SCENARIO_ROOT,
            ready_timeout=1800, cleanup_timeout=900,
        )
        prepared = flow.prepare()
        flow.open()
        flow.wait_ready()
        token = prepared.teams[0]["team_token"]
        red = team_session(endpoints, token)
        contestant = OfficeIntranetContestant(
            walkthrough=V2_WALKTHROUGH,
            objective_scores=V2_EXPECTED_OBJECTIVE_SCORES,
        )
        access0 = contestant.connect(SolveContext(endpoints, token, tmp_path / "before"), client=red)
        flags0 = contestant.read_flags(access0)
        for objective in sorted(flags0):
            result = submit_flag_via_endpoints(
                endpoints, access0.agent_token, access0.assignment_id, flags0[objective]
            )
            assert result["status"] == "correct"
            assert result["score_delta"] == V2_EXPECTED_OBJECTIVE_SCORES[objective]

        rows = lambda: admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]
        get = lambda: next(r for r in rows() if r["assignment_id"] == access0.assignment_id)
        topology = get()["topology_name"]
        probe = ReferenceContestant(wg_timeout=5)
        reachable = lambda access: probe.reachability(access, [(access.portal_ip, 80)], timeout=3)[0]
        assert reachable(access0)

        control(admin, get(), "pause")
        wait(lambda: get().get("admin_paused") and not get().get("suspend_pending") and not containers(topology))
        assert not reachable(access0)

        control(admin, get(), "resume")
        wait(lambda: get()["phase"] == "ready" and get()["active"])
        assert get()["generation"] == access0.generation
        assert containers(topology)
        assert not reachable(access0)

        red = team_session(endpoints, token)
        access1 = contestant.connect(SolveContext(endpoints, token, tmp_path / "after"), client=red)
        assert reachable(access1)
        flags1 = contestant.read_flags(access1)
        assert flags1 == flags0, "pause/resume must preserve all seven same-generation flags"
        for objective in sorted(flags1):
            result = submit_flag_via_endpoints(
                endpoints, access1.agent_token, access1.assignment_id, flags1[objective]
            )
            assert result["status"] == "already_solved" and result["score_delta"] == 0
        progress = red.get(f"/v1/contestant/assignments/{access1.assignment_id}/progress")
        assert progress["solved"] == 7 and progress["score"] == V2_EXPECTED_TOTAL_SCORE

        flow.archive()
        flow.wait_cleanup(timeout=900)
    finally:
        if flow:
            flow.best_effort_cleanup()
        try:
            stack.capture_diagnostics()
        finally:
            stack.stop()
