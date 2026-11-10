"""Invitation lifecycle checks shared by real E2E suites.

A team invitation is one-time and Origin-bound: preview is allowed while it is
redeemable, activation consumes it, and both replay and post-consumption
preview must fail. ``InvitationProbe`` exercises those boundaries around the
flow's own activation call without taking over token issuance.
"""

from __future__ import annotations

from .api import APIClient, APIError, HTTPTransport, cookie_opener


class InvitationProbe:
    """Probe selected invitations before and after the flow activates them.

    ``labels`` limits probing to fixture team labels; the invitation endpoints
    are rate-limited per peer, so a four-team fixture keeps the full probe on
    representative teams instead of multiplying calls.
    """

    def __init__(
        self,
        endpoints,
        *,
        labels: set[str] | None = None,
        anonymous: APIClient | None = None,
    ) -> None:
        self.endpoints = endpoints
        self.labels = labels
        self.anonymous = anonymous or APIClient(
            endpoints.web, HTTPTransport(cookie_opener())
        )
        self.probed: list[str] = []

    def before_activation(self, team, created: dict) -> None:
        if self.labels is not None and team.team_id not in self.labels:
            return
        raw = created["invitation"]
        preview = self.anonymous.post("/auth/team/invitation", {"invitation": raw})
        if preview.get("team_id") != created["team_id"]:
            raise RuntimeError("invitation preview returned a different team")
        self._expect_status(
            403,
            "POST",
            "/auth/team/invitation",
            {"invitation": raw},
            extra_headers={"Origin": "http://invalid.example"},
        )
        self._expect_status(
            403,
            "POST",
            "/auth/team/activate",
            {"invitation": raw},
            extra_headers={"Origin": "http://invalid.example"},
        )
        self.probed.append(team.team_id)

    def after_activation(self, team, created: dict) -> None:
        if team.team_id not in self.probed:
            return
        raw = created["invitation"]
        self._expect_status(409, "POST", "/auth/team/activate", {"invitation": raw})
        self._expect_status(409, "POST", "/auth/team/invitation", {"invitation": raw})

    def _expect_status(
        self,
        status: int,
        method: str,
        path: str,
        payload: dict,
        *,
        extra_headers: dict[str, str] | None = None,
    ) -> None:
        try:
            self.anonymous.request(method, path, payload, extra_headers=extra_headers)
        except APIError as error:
            if error.status != status:
                raise RuntimeError(
                    f"{method} {path} returned {error.status}, expected {status}"
                ) from error
            return
        raise RuntimeError(f"{method} {path} unexpectedly succeeded")
