"""Shared observation platform fixture (real Tetragon, files, Loki, gateway)."""
from __future__ import annotations

from dataclasses import dataclass, replace
from pathlib import Path
import shutil

import pytest
import yaml

from tests.e2e.harness.api import APIClient
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, Team, load_fixture
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack
from tests.e2e.harness.observability import OBSERVABILITY_PROFILES, topology_container, wait_sensor

ROOT = Path(__file__).resolve().parents[3]


@dataclass
class ObservedTeam:
    client: APIClient
    assignment: str
    topology: str
    container: str


@dataclass
class ObservedPlatform:
    stack: Stack
    flow: CompetitionFlow
    teams: list[ObservedTeam]
    files: Path



def observed_pairs(pairings, prepared_teams, rows):
    """Each red team's active row and its blue observer's token.

    Fixture pairings name teams by label; the platform assigns the team ids.
    """
    by_label = {team["label"]: team for team in prepared_teams}
    pairs = []
    for red, blue in pairings:
        red_id = by_label[red]["team_id"]
        row = next(r for r in rows if r["team_id"] == red_id and r["active"])
        pairs.append((row, by_label[blue]["team_token"]))
    return pairs

@pytest.fixture(scope="module")
def observed(tmp_path_factory):
    artifacts = tmp_path_factory.mktemp("e2e-observability")
    stack = Stack.create(artifacts, profiles=OBSERVABILITY_PROFILES)
    flow = None
    try:
        endpoints = stack.start()
        wait_sensor(stack)
        # Keep real scenario publication and runtime provisioning; only add a
        # controlled liveness declaration to a temporary copy of the L1 bundle.
        scenarios = artifacts / "scenarios"
        scenario = scenarios / "observability"
        shutil.copytree(ROOT / "campaigns/scenarios/archive/L1-struts2-v1", scenario)
        sla = yaml.safe_load((scenario / "sla.yaml").read_text())
        sla["sla"]["internal"].append({"service": "observability-probe", "node": "web",
                                       "process": {"binary": "sleep", "args": "731"}})
        (scenario / "sla.yaml").write_text(yaml.safe_dump(sla))
        fixture = replace(
            load_fixture(ROOT / "tests/e2e/fixtures/campaign.yaml"), campaign_id="e2e-obs",
            scenarios=["observability"],
            teams=[Team("red-a", "Red A"), Team("blue-a", "Blue A"),
                   Team("red-b", "Red B"), Team("blue-b", "Blue B")],
            pairings=(("red-a", "blue-a"), ("red-b", "blue-b")))
        admin = AdminSession().login(endpoints)
        flow = CompetitionFlow(admin, Report(), fixture, scenario_root=scenarios,
                               absence_probe=CleanupAssertions.for_stack(stack).verify)
        prepared = flow.prepare()
        flow.open()
        rows = flow.wait_ready()
        teams = []
        for row, blue_token in observed_pairs(fixture.pairings, prepared.teams, rows):
            topology = row["topology_name"]
            teams.append(ObservedTeam(team_session(endpoints, blue_token), row["assignment_id"],
                                      topology, topology_container(topology)))
        yield ObservedPlatform(stack, flow, teams, artifacts / "state/campaigns/observations")
    finally:
        clean = flow is None
        try:
            if flow:
                flow.best_effort_cleanup()
                if flow.campaign_id:
                    cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
                    clean = cleanup.clean
                    assert clean, cleanup.residual()
                else:
                    clean = True
        finally:
            try:
                stack.capture_diagnostics()
            finally:
                if clean:
                    stack.stop()
                else:
                    pytest.exit(f"RETAINED {stack.project}: cleanup unconfirmed; journal preserved", returncode=1)
