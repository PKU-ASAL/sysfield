"""Unit tests for scoreboard lookups."""

import pytest

from tests.e2e.harness.scoreboard import scoreboard_row, scoreboard_score


class FakeAdmin:
    def __init__(self, standings):
        self.standings = standings
        self.paths = []

    def get(self, path):
        self.paths.append(path)
        return {"standings": self.standings}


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
