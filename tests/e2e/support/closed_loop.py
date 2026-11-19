"""Closed-loop checkpoint projections shared by the suite and its unit tests."""
from __future__ import annotations

from tests.e2e.harness.api import APIClient
from tests.e2e.harness.progress import assignment_progress

# First flag of every scenario is worth 100 (canary value), so three solves per
# team are exactly 300. Pinning the total catches a "correct" submission that
# awards 0. The remaining objectives (records-flag, 200 each) stay unsolved and
# make the per-lane total meaningful.
FULL_SOLVE_SCORE = 300
FLAG_SCORE = 100
LANE_GOALS = (2, 2, 1)  # ordinal → scoring objectives
LANE_KEYS = (
    ("web-flag", "records-flag"),
    ("portal-flag", "records-flag"),
    ("flag",),
)


def _match_for(row: dict, *, role: str, red_team_id: str) -> dict:
    matches = [
        match
        for match in row["matches"]
        if match["role"] == role and match["red_team_id"] == red_team_id
    ]
    assert len(matches) == 1, (role, red_team_id, row["matches"])
    return matches[0]


def _assert_lanes(lanes: list[dict], *, solved: int, awarded: int) -> None:
    """Assert ordinal lanes, total objectives and the solved prefix per lane."""
    assert [lane["ordinal"] for lane in lanes] == [0, 1, 2]
    assert [lane["total"] for lane in lanes] == list(LANE_GOALS)
    assert [lane["solved"] for lane in lanes] == [solved] * 3
    for lane, goals, keys in zip(lanes, LANE_GOALS, LANE_KEYS):
        assert [goal["key"] for goal in lane["goals"]] == list(keys), lane
        assert [goal["number"] for goal in lane["goals"]] == list(range(1, goals + 1))
        assert [goal["solved"] for goal in lane["goals"]] == (
            [True] * solved + [False] * (goals - solved)
        )
    points = sum(
        goal["points"]
        for lane in lanes
        for goal in lane["goals"]
        if goal["solved"]
    )
    assert points == awarded


def _assert_team_checkpoints(page: dict, red: dict, blue: dict) -> None:
    """Assert one red team's lanes and its observer's read-only projection.

    The observer is also an enrolled red team, so its row owns a second Match:
    the paired red projection plus its own unsolved, inactive lanes.
    """
    by_id = {team["id"]: team for team in page["teams"]}
    red_row = by_id[red["team_id"]]
    assert red_row["activated"] is True, red_row
    assert len(red_row["matches"]) == 1, red_row
    match = _match_for(red_row, role="red", red_team_id=red["team_id"])
    _assert_lanes(match["lanes"], solved=1, awarded=FULL_SOLVE_SCORE)

    blue_row = by_id[blue["team_id"]]
    assert blue_row["activated"] is True, blue_row
    assert len(blue_row["matches"]) == 2, blue_row
    own = _match_for(blue_row, role="red", red_team_id=blue["team_id"])
    _assert_lanes(own["lanes"], solved=0, awarded=0)
    observer = _match_for(blue_row, role="observer", red_team_id=red["team_id"])
    assert observer["lanes"] == match["lanes"], "observer must see the red seat's exact lanes"


def _assert_contestant_progress(client: APIClient, rows: list[dict]) -> None:
    """Assert the red seat's own ordinal checkpoints for every Assignment."""
    for row in rows:
        progress = assignment_progress(client, row["assignment_id"])
        total = LANE_GOALS[row["ordinal"]]
        assert progress["solved"] == 1, progress
        assert progress["score"] == FLAG_SCORE, progress
        assert [item["number"] for item in progress["items"]] == list(range(1, total + 1))
        assert [item["solved"] for item in progress["items"]] == [True] + [False] * (total - 1)
