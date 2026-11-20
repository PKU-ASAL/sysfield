"""Unit tests for scoreboard lookups."""

import pytest

from tests.e2e.harness.scoreboard import scoreboard_row, scoreboard_score, scoreboard_series


class FakeAdmin:
    def __init__(self, standings, series=()):
        self.standings = standings
        self.series = list(series)
        self.paths = []

    def get(self, path):
        self.paths.append(path)
        return {"standings": self.standings, "series": self.series}


def test_row_is_scoped_to_the_campaign_and_team_id():
    admin = FakeAdmin(
        [
            {"campaign_id": "other", "team_id": "team-a", "name": "A", "score": 5},
            {"campaign_id": "e2e", "team_id": "team-b", "name": "team-a", "score": 7},
            {
                "campaign_id": "e2e",
                "team_id": "team-a",
                "name": "renamed squad",
                "score": 300,
            },
        ]
    )
    assert scoreboard_row(admin, "e2e", "team-a")["score"] == 300
    assert admin.paths == ["/v1/scoreboard?campaign_id=e2e"]


def test_missing_team_has_no_row_and_no_score():
    admin = FakeAdmin(
        [{"campaign_id": "e2e", "team_id": "team-b", "name": "team-a", "score": 0}]
    )
    assert scoreboard_row(admin, "e2e", "team-a") is None
    with pytest.raises(AssertionError, match="team-a is absent"):
        scoreboard_score(admin, "e2e", "team-a")


def test_series_is_scoped_to_the_campaign_and_team_id():
    # The series name is the editable team display name, never the team id.
    admin = FakeAdmin([], series=[
        {"campaign_id": "other", "team_id": "team-a", "name": "Team A", "points": [{"score": 5}]},
        {"campaign_id": "e2e", "team_id": "team-b", "name": "team-a", "points": [{"score": 7}]},
        {"campaign_id": "e2e", "team_id": "team-a", "name": "Team A", "points": [{"score": 300}]},
    ])
    assert scoreboard_series(admin, "e2e", "team-a")["points"][-1]["score"] == 300
    assert admin.paths == ["/v1/scoreboard/history?campaign_id=e2e"]
    with pytest.raises(AssertionError, match="team-c has no score series"):
        scoreboard_series(admin, "e2e", "team-c")
