"""Office-intranet L3 scenario acceptance — the ``e2e-office-intranet`` suite.

Deploys an isolated platform stack, builds the scenario's 13-node routed
topology, and runs the deterministic OfficeIntranetContestant through the real
WireGuard path: the full six-flag walkthrough must succeed, the submitted flags
must score the scenario's fixed total (1900), and the honeypot's fake flag must
be rejected (asserted inside the driver). Requires Docker, Sysbox and a
root-capable WireGuard data plane; runs in an isolated environment, not against
an already-running platform.
"""

from __future__ import annotations

import tempfile
from pathlib import Path

import pytest

from tests.e2e.harness.auth import AdminSession
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.office_intranet import (
    EXPECTED_TOTAL_SCORE,
    OfficeIntranetContestant,
)
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack

ROOT = Path(__file__).resolve().parents[4]
SCENARIO_ROOT = ROOT / "campaigns" / "scenarios"
FIXTURE_PATH = Path(__file__).resolve().parents[2] / "fixtures" / "campaign-office-intranet.yaml"


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    artifact = tmp_path_factory.mktemp("e2e-office-intranet")
    stack = Stack.create(artifact)
    try:
        endpoints = stack.start()
        yield stack, endpoints
    finally:
        stack.capture_diagnostics()
        stack.stop()


def test_office_intranet_full_walkthrough(platform, request) -> None:
    stack, endpoints = platform
    report = Report()
    admin = AdminSession().login(endpoints)
    flow = CompetitionFlow(admin, report, load_fixture(FIXTURE_PATH), scenario_root=SCENARIO_ROOT)
    request.addfinalizer(flow.best_effort_cleanup)

    prepared = flow.prepare()
    flow.open()
    flow.wait_ready()

    team = prepared.teams[0]
    with tempfile.TemporaryDirectory(prefix="sysfield-e2e-office-") as workspace:
        result = OfficeIntranetContestant().solve(
            SolveContext(endpoints, team["team_token"], Path(workspace))
        )
    assert result.solved, result.error
    assert result.score == EXPECTED_TOTAL_SCORE
