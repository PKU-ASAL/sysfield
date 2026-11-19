"""Checkpoint projections: admin team-progress pagination and contestant progress."""

from __future__ import annotations

import json
from urllib.parse import parse_qs, urlsplit

import pytest

from tests.e2e.harness.api import APIClient, Response
from tests.e2e.harness.progress import (
    all_team_progress,
    assignment_progress,
    red_lanes_by_team,
    team_progress,
    team_progress_csv,
)


class FakeTransport:
    def __init__(self) -> None:
        self.requests: list[tuple[str, str, dict, bytes | None]] = []
        self.handler = None

    def request(self, method: str, url: str, headers, body: bytes | None) -> Response:
        self.requests.append((method, url, dict(headers), body))
        return self.handler(method, url, headers, body)


def json_response(status: int, payload) -> Response:
    return Response(status, {"Content-Type": "application/json"}, json.dumps(payload).encode())


def test_pagination_follows_next_until_exhausted() -> None:
    transport = FakeTransport()
    pages = {
        "": {"teams": [{"id": "team-a"}], "next": "team-a"},
        "team-a": {"teams": [{"id": "team-b"}], "next": "team-b"},
        "team-b": {"teams": [], "next": ""},
    }

    def handler(method, url, headers, body):
        after = parse_qs(urlsplit(url).query).get("after", [""])[0]
        return json_response(200, pages[after])

    transport.handler = handler
    teams = all_team_progress(APIClient("http://e2e", transport), "campaign")
    assert [team["id"] for team in teams] == ["team-a", "team-b"]
    assert [urlsplit(request[1]).path for request in transport.requests] == [
        "/v1/campaigns/campaign/team-progress",
    ] * 3


def test_pagination_rejects_a_repeated_team() -> None:
    transport = FakeTransport()
    pages = {
        "": {"teams": [{"id": "team-a"}], "next": "team-a"},
        "team-a": {"teams": [{"id": "team-a"}], "next": "team-a"},
    }
    transport.handler = lambda method, url, headers, body: json_response(
        200, pages[parse_qs(urlsplit(url).query).get("after", [""])[0]]
    )
    with pytest.raises(RuntimeError, match="repeated"):
        all_team_progress(APIClient("http://e2e", transport), "campaign")


def test_search_and_limit_are_url_encoded() -> None:
    transport = FakeTransport()
    transport.handler = lambda method, url, headers, body: json_response(200, {"teams": []})
    team_progress(APIClient("http://e2e", transport), "campaign", search="Red A", limit=1)
    query = parse_qs(urlsplit(transport.requests[0][1]).query)
    assert query == {"search": ["Red A"], "limit": ["1"]}


def test_csv_returns_the_bounded_page_body() -> None:
    transport = FakeTransport()
    transport.handler = lambda method, url, headers, body: Response(
        200, {"Content-Type": "text/csv; charset=utf-8"}, b"team_id,team_name\nteam-a,Red A\n"
    )
    body = team_progress_csv(APIClient("http://e2e", transport), "campaign")
    assert body.startswith("team_id,team_name")
    assert "format=csv" in transport.requests[0][1]


def test_red_lanes_are_the_teams_own_problems_only() -> None:
    # An observer team's page also carries the observed red match (role
    # "observer"); a blue seat's page carries the paired match with role
    # "blue". Counting either as the team's own lanes makes a three-scenario
    # team look like it has six.
    page = {"teams": [
        {"id": "team-a", "matches": [
            {"role": "red", "lanes": [{"assignment_id": "own-1"}, {"assignment_id": "own-2"}]},
            {"role": "observer", "lanes": [{"assignment_id": "observed-1"}]},
        ]},
        {"id": "team-b", "matches": [
            {"role": "blue", "lanes": [{"assignment_id": "paired-1"}]},
        ]},
    ]}
    assert red_lanes_by_team(page) == {"team-a": [{"assignment_id": "own-1"}, {"assignment_id": "own-2"}]}


def test_csv_failure_is_an_error_not_an_empty_result() -> None:
    transport = FakeTransport()
    transport.handler = lambda method, url, headers, body: Response(503, {}, b"unavailable")
    with pytest.raises(RuntimeError, match="503"):
        team_progress_csv(APIClient("http://e2e", transport), "campaign")


def test_assignment_progress_quotes_the_assignment_id() -> None:
    transport = FakeTransport()
    transport.handler = lambda method, url, headers, body: json_response(
        200, {"solved": 1, "score": 100, "items": []}
    )
    assert assignment_progress(APIClient("http://e2e", transport), "a b/c") == {
        "solved": 1,
        "score": 100,
        "items": [],
    }
    assert transport.requests[0][1] == "http://e2e/v1/contestant/assignments/a%20b%2Fc/progress"
