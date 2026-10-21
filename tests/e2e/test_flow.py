"""Core competition flow against an isolated stack — the ``e2e-flow`` suite.

This deterministic test deploys an isolated platform stack, drives the admin
lifecycle, runs the reference contestant through the real WireGuard tunnel, and
asserts scoreboard, history, wrong-flag rejection and cleanup. It requires
Docker, Sysbox and a root-capable WireGuard data plane, so it runs in an
isolated environment (``make test SUITE=e2e-flow``), not against an
already-running platform.
"""

from __future__ import annotations

import tempfile
from pathlib import Path

import pytest

from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import AdminSession
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.reference import ReferenceContestant
from tests.e2e.harness.package import prepare_package
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack

ROOT = Path(__file__).resolve().parents[2]
SCENARIO_ROOT = ROOT / "campaigns" / "scenarios"
FIXTURE_PATH = Path(__file__).resolve().parent / "fixtures" / "campaign.yaml"


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    artifact = tmp_path_factory.mktemp("e2e-flow")
    stack = Stack.create(artifact)
    try:
        endpoints = stack.start()
        yield stack, endpoints
    finally:
        stack.capture_diagnostics()
        stack.stop()


def _scoreboard_row(admin: APIClient, campaign_id: str, team_id: str) -> dict | None:
    standings = admin.get("/v1/scoreboard").get("standings", [])
    for entry in standings:
        if entry.get("campaign_id") == campaign_id and entry.get("name", "").endswith(team_id):
            return entry
    return None


def test_reference_contestant_solves_and_scores(platform, request) -> None:
    stack, endpoints = platform
    report = Report()
    admin = AdminSession().login(endpoints)
    flow = CompetitionFlow(admin, report, load_fixture(FIXTURE_PATH), scenario_root=SCENARIO_ROOT, absence_probe=CleanupAssertions.for_stack(stack).verify)
    request.addfinalizer(flow.best_effort_cleanup)

    prepared = flow.prepare()
    flow.open()
    flow.wait_ready()

    team_a = prepared.teams[0]
    with tempfile.TemporaryDirectory(prefix="cyberfield-e2e-team-a-") as workspace:
        result = ReferenceContestant().solve(
            SolveContext(endpoints, team_a["team_token"], Path(workspace))
        )
    assert result.solved, result.error
    # Each scenario's first flag is worth 100 (canary value) and scoring is
    # fixed until a scenario declares a decay policy, so a full 3-scenario solve
    # is exactly 300. Pinning the exact total (not just "> 0") catches a
    # "correct" submit that awards 0 for any scenario.
    assert result.score == 300

    # Scenario switching recycled the solved scenarios' environments: after
    # solving all three in ordinal order, only the last stays active and the
    # earlier two are released (phase "gone").
    team_a_id = prepared.teams[0]["team_id"]
    rows = admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]
    team_a_rows = [a for a in rows if a.get("team_id") == team_a_id]
    assert len(team_a_rows) == 3, f"expected 3 assignments for team-a, got {len(team_a_rows)}"
    assert sum(1 for a in team_a_rows if a.get("active")) == 1
    assert sum(1 for a in team_a_rows if a.get("phase") == "gone") == 2

    # Wrong-flag rejection: the non-solving team submits a bogus flag.
    team_b = prepared.teams[1]
    with tempfile.TemporaryDirectory(prefix="cyberfield-e2e-team-b-") as workspace:
        prepared_b = prepare_package(endpoints, team_b["team_token"], Path(workspace))
        submit = APIClient(endpoints.web, HTTPTransport(cookie_opener()))
        wrong = submit.post_bearer(
            f"/v1/contestant/assignments/{prepared_b.assignment_id}/submit",
            {"flag": "0" * 64},
            prepared_b.agent_token,
        )
    assert wrong["status"] == "incorrect"

    # Scoreboard: team-a scored; team-b (no solve) is absent or lower.
    row_a = _scoreboard_row(admin, flow.campaign_id, "team-a")
    assert row_a is not None and row_a["score"] == 300
    row_b = _scoreboard_row(admin, flow.campaign_id, "team-b")
    assert row_b is None or row_b["score"] < row_a["score"]

    # History: team-a's cumulative series reaches its awarded score.
    series = {
        s["name"]: s for s in admin.get("/v1/scoreboard/history").get("series", [])
    }
    row = next(s for name, s in series.items() if name.endswith("team-a"))
    assert row["points"]
    assert row["points"][-1]["score"] == row_a["score"]

    flow.archive()
    flow.wait_cleanup()
    assert [s.name for s in report.stages] == ["prepare", "open", "wait_ready", "archive", "wait_cleanup"]

    cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
    assert cleanup.clean, cleanup.residual()


def test_ready_assignment_restores_after_full_and_rapid_switches(platform, request, tmp_path) -> None:
    """Regression for ready A→B→A, including a quick return during teardown.

    Uses real Sysbox and WireGuard in the isolated stack. Fixed blocking/run
    interleavings are covered by Go tests; this checks the complete adapter path.
    """
    from dataclasses import replace
    import time

    from tests.e2e.harness.auth import team_session
    from tests.e2e.harness.contestants.reference import ConnectedAccess, derive_target
    from tests.e2e.harness.package import list_assignments

    stack, endpoints = platform
    admin = AdminSession().login(endpoints)
    fixture = load_fixture(FIXTURE_PATH)
    fixture = replace(fixture, teams=fixture.teams[:1], scenarios=fixture.scenarios[:2])
    flow = CompetitionFlow(admin, Report(), fixture, scenario_root=SCENARIO_ROOT, absence_probe=CleanupAssertions.for_stack(stack).verify)
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()
    flow.open()
    flow.wait_ready()
    team = prepared.teams[0]
    client = team_session(endpoints, team["team_token"])
    assignments = list_assignments(endpoints, team["team_token"], client=client)
    first, second = assignments
    first_id, second_id = first["assignment_id"], second["assignment_id"]
    contestant = ReferenceContestant()
    original = prepare_package(
        endpoints, team["team_token"], tmp_path / "original", assignment_id=first_id, client=client,
    )
    original_access = ConnectedAccess(first_id, first["display_name"], original.wg_conf)
    original_flag = contestant.read_flag(original_access)
    original_target = derive_target(original.wg_conf.read_text())
    original_detail = admin.get(f"/v1/assignments/{first_id}")

    client.post(f"/v1/contestant/assignments/{second_id}/activate")
    contestant._wait_ready(client, second_id)
    deadline = time.monotonic() + 600
    while True:
        rows = client.get("/v1/contestant/me")["assignments"]
        old = next(row for row in rows if row["assignment_id"] == first_id)
        if old.get("phase") == "gone":
            break
        assert time.monotonic() < deadline, "suspended ready environment never released"
        time.sleep(1)

    # Full release must recover in the same topology generation/address space.
    client.post(f"/v1/contestant/assignments/{first_id}/activate")
    contestant._wait_ready(client, first_id)
    restored_detail = admin.get(f"/v1/assignments/{first_id}")
    assert restored_detail["topology"]["name"] == original_detail["topology"]["name"]

    # Immediately return again: the accepted teardown must finish before apply.
    client.post(f"/v1/contestant/assignments/{second_id}/activate")
    client.post(f"/v1/contestant/assignments/{first_id}/activate")
    contestant._wait_ready(client, first_id)
    restored = prepare_package(
        endpoints, team["team_token"], tmp_path / "restored", assignment_id=first_id, client=client,
    )
    assert derive_target(restored.wg_conf.read_text()) == original_target
    restored_access = ConnectedAccess(first_id, first["display_name"], restored.wg_conf)
    assert contestant.read_flag(restored_access) == original_flag
    assert contestant.reachability(original_access, [original_target]) == [False]
    rows = client.get("/v1/contestant/me")["assignments"]
    assert [row["assignment_id"] for row in rows if row.get("active")] == [first_id]
    flow.archive()
    flow.wait_cleanup()
    cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
    assert cleanup.clean, cleanup.residual()
