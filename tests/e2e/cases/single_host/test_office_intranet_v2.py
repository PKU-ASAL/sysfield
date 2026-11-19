"""Office intranet v2 seven-flag acceptance through real WireGuard access."""

from __future__ import annotations

import tempfile
from pathlib import Path

import pytest

from tests.e2e.harness.auth import AdminSession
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
    artifact = tmp_path_factory.mktemp("e2e-office-intranet-v2")
    stack = Stack.create(artifact)
    try:
        endpoints = stack.start()
        yield stack, endpoints
    finally:
        stack.capture_diagnostics()
        stack.stop()


def test_office_intranet_v2_full_walkthrough(platform, request) -> None:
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

    team = prepared.teams[0]
    contestant = OfficeIntranetContestant(
        walkthrough=V2_WALKTHROUGH,
        objective_scores=V2_EXPECTED_OBJECTIVE_SCORES,
    )
    with tempfile.TemporaryDirectory(prefix="sysfield-e2e-office-v2-") as workspace:
        result = contestant.solve(SolveContext(endpoints, team["team_token"], Path(workspace)))
    assert result.solved, result.error
    assert result.score == V2_EXPECTED_TOTAL_SCORE == 2100
