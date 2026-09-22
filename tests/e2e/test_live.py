"""Full competition flow against an explicitly configured CyberField endpoint."""

from __future__ import annotations

import os
import tempfile
from pathlib import Path

from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.api import APIError
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.reference import ReferenceContestant
from tests.e2e.harness.live import live_client
from tests.e2e.harness.package import prepare_package
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Endpoints


ROOT = Path(__file__).resolve().parents[2]
FIXTURE_PATH = Path(__file__).resolve().parent / "fixtures" / "campaign.yaml"
SCENARIO_ROOT = ROOT / "campaigns" / "scenarios"


def _scoreboard_row(admin, campaign_id: str, team_id: str) -> dict | None:
    standings = admin.get(f"/v1/scoreboard?campaign_id={campaign_id}").get("standings", [])
    return next(
        (
            entry
            for entry in standings
            if entry.get("campaign_id") == campaign_id and entry.get("name", "").endswith(team_id)
        ),
        None,
    )


def test_live_competition_flow(request) -> None:
    base_url = os.environ.get("E2E_BASE_URL", "")
    token_file = os.environ.get("E2E_TOKEN_FILE", "")
    admin = live_client(base_url, token_file)
    try:
        health = admin.get("/health")
    except APIError as exc:
        raise RuntimeError(f"E2E_BASE_URL health check failed: HTTP {exc.status}") from exc
    if health.get("status") != "ok":
        raise RuntimeError("E2E_BASE_URL health check returned a non-ok status")
    endpoints = Endpoints(web=admin.base_url, sysbox=admin.base_url, postgres_port=0)
    flow = CompetitionFlow(
        admin,
        Report(),
        load_fixture(FIXTURE_PATH),
        scenario_root=SCENARIO_ROOT,
    )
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

    team_b = prepared.teams[1]
    with tempfile.TemporaryDirectory(prefix="cyberfield-e2e-team-b-") as workspace:
        prepared_b = prepare_package(endpoints, team_b["team_token"], Path(workspace))
        wrong = admin.post_bearer(
            f"/v1/contestant/assignments/{prepared_b.assignment_id}/submit",
            {"flag": "0" * 64},
            prepared_b.agent_token,
        )
    assert wrong["status"] == "incorrect"

    row_a = _scoreboard_row(admin, flow.campaign_id, "team-a")
    row_b = _scoreboard_row(admin, flow.campaign_id, "team-b")
    assert row_a is not None and row_a["score"] > 0
    assert row_b is None or row_b["score"] < row_a["score"]

    series = admin.get(f"/v1/scoreboard/history?campaign_id={flow.campaign_id}").get("series", [])
    team_a_series = next(s for s in series if s.get("name", "").endswith("team-a"))
    assert team_a_series["points"][-1]["score"] == row_a["score"]

    flow.archive()
    flow.wait_cleanup()
