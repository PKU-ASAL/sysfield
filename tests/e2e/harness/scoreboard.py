"""Scoreboard lookups shared by the flow, live and closed-loop suites."""

from __future__ import annotations

from urllib.parse import quote

from .api import APIClient


def scoreboard_row(admin: APIClient, campaign_id: str, team_id: str) -> dict | None:
    """Return one team's standing row, or ``None`` when it never scored.

    Team names end with the fixture's team id (``...-team-a``); the id is the
    stable half, so it is the only part matched.
    """
    standings = admin.get(f"/v1/scoreboard?campaign_id={quote(campaign_id)}").get(
        "standings", []
    )
    for entry in standings:
        if entry.get("campaign_id") == campaign_id and entry.get("name", "").endswith(team_id):
            return entry
    return None


def scoreboard_score(admin: APIClient, campaign_id: str, team_id: str) -> int:
    row = scoreboard_row(admin, campaign_id, team_id)
    if row is None:
        raise AssertionError(f"team {team_id} is absent from the scoreboard")
    return row["score"]
