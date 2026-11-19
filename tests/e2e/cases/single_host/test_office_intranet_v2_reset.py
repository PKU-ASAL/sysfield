"""Office intranet v2 reset rotates all seven flags without duplicate awards."""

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
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack

ROOT = Path(__file__).resolve().parents[4]
SCENARIO_ROOT = ROOT / "campaigns" / "scenarios"
FIXTURE_PATH = Path(__file__).resolve().parents[2] / "fixtures" / "campaign-office-intranet-v2.yaml"


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    artifact = tmp_path_factory.mktemp("e2e-office-intranet-v2-reset")
    stack = Stack.create(artifact)
    try:
        endpoints = stack.start()
        yield stack, endpoints
    finally:
        stack.capture_diagnostics()
        stack.stop()


def test_office_intranet_v2_reset_replay(platform, request, tmp_path) -> None:
    stack, endpoints = platform
    admin = AdminSession().login(endpoints)
    flow = CompetitionFlow(
        admin, Report(), load_fixture(FIXTURE_PATH), scenario_root=SCENARIO_ROOT,
        ready_timeout=1800, cleanup_timeout=900,
    )
    request.addfinalizer(flow.best_effort_cleanup)

    prepared = flow.prepare()
    flow.open()
    flow.wait_ready()

    red = team_session(endpoints, prepared.teams[0]["team_token"])
    contestant = OfficeIntranetContestant(
        walkthrough=V2_WALKTHROUGH,
        objective_scores=V2_EXPECTED_OBJECTIVE_SCORES,
    )
    access0 = contestant.connect(
        SolveContext(endpoints, prepared.teams[0]["team_token"], tmp_path / "gen0"), client=red
    )
    assert access0.generation == 0
    flags0 = contestant.read_flags(access0)
    total = 0
    for objective in sorted(flags0):
        result = submit_flag_via_endpoints(
            endpoints, access0.agent_token, access0.assignment_id, flags0[objective]
        )
        assert result["status"] == "correct", f"gen0 {objective}: {result}"
        assert result["score_delta"] == V2_EXPECTED_OBJECTIVE_SCORES[objective]
        total += result["score_delta"]
    assert total == V2_EXPECTED_TOTAL_SCORE

    reset = red.reset_environment(access0.assignment_id, timeout=1800)
    assert reset["status"] == "succeeded"

    access1 = contestant.connect(
        SolveContext(endpoints, prepared.teams[0]["team_token"], tmp_path / "gen1"), client=red
    )
    assert access1.assignment_id == access0.assignment_id
    assert access1.generation == 1
    flags1 = contestant.read_flags(access1)
    assert all(flags1[o] != flags0[o] for o in flags0), "reset must rotate every objective's flag"

    for objective in sorted(flags0):
        stale = submit_flag_via_endpoints(
            endpoints, access1.agent_token, access1.assignment_id, flags0[objective]
        )
        assert stale["status"] != "correct" and stale["score_delta"] == 0, (
            f"gen0 {objective} must be rejected after reset: {stale}"
        )

    for objective in sorted(flags1):
        result = submit_flag_via_endpoints(
            endpoints, access1.agent_token, access1.assignment_id, flags1[objective]
        )
        assert result["status"] == "already_solved" and result["score_delta"] == 0, (
            f"gen1 {objective} must not double-award: {result}"
        )
    progress = red.get(f"/v1/contestant/assignments/{access1.assignment_id}/progress")
    assert progress["solved"] == 7 and progress["score"] == V2_EXPECTED_TOTAL_SCORE
