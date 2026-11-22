"""Unit tests for mapping fixture pairings onto created teams."""
from tests.e2e.support.observability import observed_pairs


def test_pairings_use_the_created_team_ids_not_fixture_labels():
    # The platform assigns team ids; fixture labels only name the teams.
    prepared = [
        {"label": "red-a", "team_id": "team-1f", "team_token": "red-a-token"},
        {"label": "blue-a", "team_id": "team-2c", "team_token": "blue-a-token"},
    ]
    rows = [
        {"team_id": "team-1f", "active": False, "assignment_id": "old"},
        {"team_id": "team-1f", "active": True, "assignment_id": "current"},
        {"team_id": "team-2c", "active": True, "assignment_id": "blue-lane"},
    ]
    pairs = observed_pairs((("red-a", "blue-a"),), prepared, rows)
    assert [(row["assignment_id"], token) for row, token in pairs] == [("current", "blue-a-token")]
