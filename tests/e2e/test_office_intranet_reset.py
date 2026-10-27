"""Office-intranet L3 scenario reset/replay — the ``e2e-office-intranet-reset`` suite.

One red seat solves generation 0 (six flags, 1900), then self-resets the
assignment through the durable reset request. Acceptance: the same assignment
comes back at generation 1 with rotated flags, the old generation's flag is
rejected, the new generation's flag is recognised as already solved with no
second award (an objective earns one award across generations), and each
generation's access package lives in its own workspace (no artifact reuse).
Requires Docker, Sysbox and a root-capable WireGuard data plane.
"""

from __future__ import annotations

from pathlib import Path

import pytest

from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.office_intranet import (
    EXPECTED_TOTAL_SCORE,
    OfficeIntranetContestant,
)
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack

ROOT = Path(__file__).resolve().parents[2]
SCENARIO_ROOT = ROOT / "campaigns" / "scenarios"
FIXTURE_PATH = Path(__file__).resolve().parent / "fixtures" / "campaign-office-intranet.yaml"


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    artifact = tmp_path_factory.mktemp("e2e-office-intranet-reset")
    stack = Stack.create(artifact)
    try:
        endpoints = stack.start()
        yield stack, endpoints
    finally:
        stack.capture_diagnostics()
        stack.stop()


def _submit(endpoints, agent_token: str, assignment_id: str, flag: str) -> dict:
    client = APIClient(endpoints.web, HTTPTransport(cookie_opener()))
    return client.post_bearer(f"/v1/contestant/assignments/{assignment_id}/submit", {"flag": flag}, agent_token)


def test_office_intranet_reset_replay(platform, request, tmp_path) -> None:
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
    contestant = OfficeIntranetContestant()

    access0 = contestant.connect(
        SolveContext(endpoints, prepared.teams[0]["team_token"], tmp_path / "gen0"), client=red
    )
    assert access0.generation == 0
    flags0 = contestant.read_flags(access0)
    total = 0
    for objective in sorted(flags0):
        result = _submit(endpoints, access0.agent_token, access0.assignment_id, flags0[objective])
        assert result["status"] == "correct", f"gen0 {objective}: {result}"
        total += result["score_delta"]
    assert total == EXPECTED_TOTAL_SCORE

    reset = red.reset_environment(access0.assignment_id, timeout=1800)
    assert reset["status"] == "succeeded"

    access1 = contestant.connect(
        SolveContext(endpoints, prepared.teams[0]["team_token"], tmp_path / "gen1"), client=red
    )
    assert access1.assignment_id == access0.assignment_id
    assert access1.generation == 1
    flags1 = contestant.read_flags(access1)
    assert all(flags1[o] != flags0[o] for o in flags0), "reset must rotate every objective's flag"

    stale = _submit(endpoints, access1.agent_token, access1.assignment_id, flags0["portal-flag"])
    assert stale["status"] != "correct" and stale["score_delta"] == 0, (
        f"gen0 flag must be rejected after the generation cutover: {stale}"
    )

    for objective in sorted(flags1):
        result = _submit(endpoints, access1.agent_token, access1.assignment_id, flags1[objective])
        assert result["status"] == "already_solved" and result["score_delta"] == 0, (
            f"gen1 {objective} must not double-award an objective solved in gen0: {result}"
        )
