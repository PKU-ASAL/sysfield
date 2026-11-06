"""Unit tests for assignment polling and bearer submission."""

import pytest

from tests.e2e.harness.assignments import submit_flag, wait_ready


class FakeContestant:
    def __init__(self, rows):
        self.rows = rows
        self.submissions = []

    def get(self, path):
        assert path == "/v1/contestant/me"
        return {"assignments": self.rows}

    def post_bearer(self, path, payload, token):
        self.submissions.append((path, payload, token))
        return {"status": "correct"}


def test_wait_ready_returns_the_matching_row():
    client = FakeContestant(
        [{"assignment_id": "b", "outcome": "queued"}, {"assignment_id": "a", "outcome": "ready"}]
    )
    row = wait_ready(client, "a", timeout=1)
    assert row["assignment_id"] == "a"


def test_wait_ready_requires_the_requested_generation():
    client = FakeContestant([{"assignment_id": "a", "outcome": "ready", "generation": 0}])
    with pytest.raises(AssertionError, match="timed out"):
        wait_ready(client, "a", generation=1, timeout=0)


def test_a_failed_outcome_is_a_verdict():
    client = FakeContestant(
        [{"assignment_id": "a", "outcome": "failed", "failure_message": "apply failed"}]
    )
    with pytest.raises(AssertionError, match="apply failed"):
        wait_ready(client, "a", timeout=1)


def test_submit_flag_uses_the_assignment_scoped_bearer_route():
    client = FakeContestant([])
    result = submit_flag(client, "cf assign/1", "agent-token", "flag-value")
    assert result["status"] == "correct"
    assert client.submissions == [
        (
            "/v1/contestant/assignments/cf%20assign%2F1/submit",
            {"flag": "flag-value"},
            "agent-token",
        )
    ]
