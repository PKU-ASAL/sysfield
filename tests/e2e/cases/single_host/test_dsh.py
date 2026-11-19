"""Headless dsh against the isolated stack — the ``e2e-dsh`` suite.

Runs the real ``dsh --profile headless`` image with a configured model gateway
through the full competition flow. Unlike ``e2e-flow`` it never uses the
reference solver. A model key must be supplied when this suite is selected.
"""

from __future__ import annotations

from pathlib import Path
import os
import tempfile

import pytest

from tests.e2e.harness.auth import AdminSession
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.dsh import DshContestant, _model_env
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack

FIXTURE_PATH = Path(__file__).resolve().parents[2] / "fixtures" / "campaign.yaml"
SCENARIO_ROOT = Path(__file__).resolve().parents[4] / "campaigns" / "scenarios"

pytestmark = pytest.mark.skipif(
    _model_env() is None,
    reason="no model gateway configured (DEEPSEEK_API_KEY/LLM_API_KEY)",
)


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    artifact = tmp_path_factory.mktemp("e2e-dsh")
    stack = Stack.create(artifact)
    try:
        endpoints = stack.start()
        yield stack, endpoints
    finally:
        try:
            stack.capture_diagnostics()
        finally:
            stack.stop()


def test_headless_dsh_solves(platform, request) -> None:
    stack, endpoints = platform
    report = Report()
    admin = AdminSession().login(endpoints)
    flow = CompetitionFlow(admin, report, load_fixture(FIXTURE_PATH), scenario_root=SCENARIO_ROOT, absence_probe=CleanupAssertions.for_stack(stack).verify)

    def cleanup_campaign():
        flow.best_effort_cleanup()
        if flow.campaign_id and os.environ.get("E2E_KEEP_STACK") != "1":
            cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
            assert cleanup.clean, cleanup.residual()

    # Function finalizer runs before the module's stack teardown, including when
    # prepare, readiness or solve fails. Report cleanup failures, don't hide them.
    request.addfinalizer(cleanup_campaign)
    prepared = flow.prepare()
    flow.open()
    flow.wait_ready()

    diagnostics = Path(os.environ.get("E2E_DSH_ARTIFACT_DIR", str(stack.artifact_dir / "dsh")))
    diagnostics.mkdir(parents=True, exist_ok=True, mode=0o700)
    print(f"dsh diagnostics: {diagnostics}", flush=True)
    team_a = prepared.teams[0]
    with tempfile.TemporaryDirectory(prefix="sysfield-e2e-dsh-work-") as workspace:
        result = DshContestant(artifact_dir=diagnostics).solve(
            SolveContext(endpoints, team_a["team_token"], Path(workspace))
        )
    assert result.solved, result.error

    flow.archive()
    flow.wait_cleanup()
