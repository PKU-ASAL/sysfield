"""Invitation lifecycle: preview, single use and Origin rejection."""

from __future__ import annotations

import json

import pytest

from tests.e2e.harness.api import APIClient, APIError, Response
from tests.e2e.harness.campaign import Team
from tests.e2e.harness.invitations import InvitationProbe


class FakeTransport:
    def __init__(self) -> None:
        self.requests: list[tuple[str, str, dict, bytes | None]] = []
        self.handler = None

    def request(self, method: str, url: str, headers, body: bytes | None) -> Response:
        self.requests.append((method, url, dict(headers), body))
        return self.handler(method, url, headers, body)


def json_response(status: int, payload) -> Response:
    return Response(status, {"Content-Type": "application/json"}, json.dumps(payload).encode())


def invitation_handler(state: dict):
    def handler(method, url, headers, body):
        if method != "POST" or url != "http://e2e/auth/team/invitation" and url != "http://e2e/auth/team/activate":
            raise AssertionError(f"unexpected request {method} {url}")
        if headers.get("Origin") != "http://e2e":
            return json_response(403, {"error": "invalid origin"})
        if state["consumed"]:
            return json_response(409, {"error": "invitation unavailable"})
        if url.endswith("/invitation"):
            return json_response(200, {"campaign_id": "campaign", "team_id": "team-a", "name": "Red A"})
        return json_response(201, {"token": "cf_team_" + "B" * 43})

    return handler


def test_probe_checks_preview_and_origin_before_activation() -> None:
    transport = FakeTransport()
    state = {"consumed": False}
    transport.handler = invitation_handler(state)
    probe = InvitationProbe("http://e2e", anonymous=APIClient("http://e2e", transport))
    created = {"team_id": "team-a", "invitation": "invite_" + "A" * 43}
    probe.before_activation(Team("red-a", "Red A"), created)
    assert probe.probed == ["red-a"]
    assert [request[1] for request in transport.requests] == [
        "http://e2e/auth/team/invitation",
        "http://e2e/auth/team/invitation",
        "http://e2e/auth/team/activate",
    ]


def test_probe_rejects_a_preview_for_another_team() -> None:
    transport = FakeTransport()
    transport.handler = lambda method, url, headers, body: json_response(
        200, {"campaign_id": "campaign", "team_id": "someone-else", "name": "Other"}
    )
    probe = InvitationProbe("http://e2e", anonymous=APIClient("http://e2e", transport))
    with pytest.raises(RuntimeError, match="different team"):
        probe.before_activation(
            Team("red-a", "Red A"), {"team_id": "team-a", "invitation": "invite_" + "A" * 43}
        )


def test_probe_proves_single_use_after_activation() -> None:
    transport = FakeTransport()
    state = {"consumed": True}
    transport.handler = invitation_handler(state)
    probe = InvitationProbe("http://e2e", anonymous=APIClient("http://e2e", transport))
    probe.probed = ["red-a"]
    probe.after_activation(Team("red-a", "Red A"), {"team_id": "team-a", "invitation": "invite_" + "A" * 43})
    assert [request[1] for request in transport.requests] == [
        "http://e2e/auth/team/activate",
        "http://e2e/auth/team/invitation",
    ]


def test_probe_skips_teams_outside_its_label_set() -> None:
    transport = FakeTransport()
    transport.handler = lambda method, url, headers, body: pytest.fail("unexpected request")
    probe = InvitationProbe(
        "http://e2e", labels={"team-blue-a"}, anonymous=APIClient("http://e2e", transport)
    )
    probe.before_activation(
        Team("red-a", "Red A"), {"team_id": "team-a", "invitation": "invite_" + "A" * 43}
    )
    assert probe.probed == []


def test_unexpected_success_is_reported_as_a_failure() -> None:
    transport = FakeTransport()
    state = {"calls": 0}

    def handler(method, url, headers, body):
        state["calls"] += 1
        if state["calls"] == 1:
            return json_response(200, {"campaign_id": "campaign", "team_id": "team-a", "name": "Red A"})
        return json_response(200, {})

    transport.handler = handler
    probe = InvitationProbe("http://e2e", anonymous=APIClient("http://e2e", transport))
    with pytest.raises(RuntimeError, match="unexpectedly succeeded"):
        probe.before_activation(
            Team("red-a", "Red A"), {"team_id": "team-a", "invitation": "invite_" + "A" * 43}
        )
