"""Checkpoint projections used by the full E2E.

``team-progress`` is the administrator's consistent snapshot of every team,
Match, lane and scoring objective; ``progress`` is the red seat's own view of
one Assignment. Both are read-only and never expose flag values or digests.
"""

from __future__ import annotations

from urllib.parse import quote, urlencode

from .api import APIClient


def _campaign_path(campaign_id: str) -> str:
    return f"/v1/campaigns/{quote(campaign_id, safe='')}/team-progress"


def team_progress(
    client: APIClient,
    campaign_id: str,
    *,
    after: str = "",
    search: str = "",
    limit: int | None = None,
) -> dict:
    """Read one bounded page; ``after`` is the previous page's ``next`` value."""
    params: dict[str, str] = {}
    if after:
        params["after"] = after
    if search:
        params["search"] = search
    if limit is not None:
        params["limit"] = str(limit)
    query = f"?{urlencode(params)}" if params else ""
    return client.get(_campaign_path(campaign_id) + query)


def all_team_progress(client: APIClient, campaign_id: str, *, limit: int = 50) -> list[dict]:
    """Follow ``next`` to exhaustion, refusing a snapshot that repeats a team.

    A repeated ID means the cursor no longer advances; silently unioning the
    pages would turn an infinite pagination bug into an apparently complete
    checkpoint report.
    """
    teams: list[dict] = []
    seen: set[str] = set()
    after = ""
    while True:
        page = team_progress(client, campaign_id, after=after, limit=limit)
        for team in page.get("teams", []):
            team_id = team["id"]
            if team_id in seen:
                raise RuntimeError(f"team-progress pagination repeated team {team_id}")
            seen.add(team_id)
            teams.append(team)
        after = page.get("next", "")
        if not after:
            return teams


def team_progress_csv(client: APIClient, campaign_id: str) -> str:
    """Read the current page as CSV; a failed request is an error, not empty data."""
    path = _campaign_path(campaign_id) + "?format=csv"
    response = client.transport.request("GET", client.base_url + path, {}, None)
    if response.status != 200:
        raise RuntimeError(f"team-progress CSV failed with HTTP {response.status}")
    return response.body.decode("utf-8")


def red_lanes_by_team(page: dict) -> dict[str, list[dict]]:
    """Project one team-progress page to each team's own red lanes.

    An observer team's page also lists the observed red match (role
    ``observer``), and a blue seat's page lists its paired match as ``blue``.
    Those lanes belong to another team's progress; counting them would make a
    three-scenario team appear to have six assignments.
    """
    lanes: dict[str, list[dict]] = {}
    for team in page.get("teams", []):
        for match in team.get("matches", []):
            if match.get("role") != "red":
                continue
            lanes.setdefault(team["id"], []).extend(match.get("lanes", []))
    return lanes


def assignment_progress(client: APIClient, assignment_id: str) -> dict:
    """Return the red seat's ordinal checkpoints for one Assignment."""
    return client.get(
        f"/v1/contestant/assignments/{quote(assignment_id, safe='')}/progress"
    )
