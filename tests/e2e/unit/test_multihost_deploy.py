"""Unit tests for the deployment suite's reference wiring."""
from pathlib import Path
from types import SimpleNamespace

from tests.e2e.cases.multihost import test_multihost_deploy as suite


def test_reference_teams_solve_in_separate_workspaces(monkeypatch, tmp_path: Path) -> None:
    # Teams solve concurrently and each writes its own WireGuard config; a
    # shared directory lets one team bring up a tunnel with another team's keys.
    seen = {}

    def solve(team, index, endpoints, stack, admin, campaign_id, workspace):
        seen[team["team_id"]] = workspace
        return team["team_id"]

    monkeypatch.setattr(suite, "solve_guest_team", solve)
    prepared = SimpleNamespace(teams=[{"team_id": f"team-{letter}"} for letter in "abc"])
    results = suite.solve_teams("reference", prepared, None, tmp_path, tmp_path / "diagnostics", None, None, "e2e")
    assert results == {"team-a": "team-a", "team-b": "team-b", "team-c": "team-c"}
    assert len(set(seen.values())) == 3
    assert all(path.parent == tmp_path for path in seen.values())
