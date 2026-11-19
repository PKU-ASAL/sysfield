"""The full E2E's checkpoint assertions, exercised without a real stack."""

from __future__ import annotations

import copy

import pytest

from tests.e2e.support.closed_loop import _assert_contestant_progress, _assert_team_checkpoints


def _lane(ordinal: int, keys: tuple[str, ...], *, solved: int) -> dict:
    return {
        "ordinal": ordinal,
        "total": len(keys),
        "solved": solved,
        "goals": [
            {
                "number": number,
                "key": key,
                "points": 100 if number == 1 else 200,
                "solved": number <= solved,
            }
            for number, key in enumerate(keys, 1)
        ],
    }


LANE_KEYS = (
    ("web-flag", "records-flag"),
    ("portal-flag", "records-flag"),
    ("flag",),
)


def _lanes(*, solved: int) -> list[dict]:
    return [_lane(ordinal, keys, solved=solved) for ordinal, keys in enumerate(LANE_KEYS)]


def _page() -> dict:
    red_lanes = _lanes(solved=1)
    return {
        "teams": [
            {
                "id": "red-a",
                "activated": True,
                "matches": [
                    {"role": "red", "red_team_id": "red-a", "lanes": red_lanes},
                ],
            },
            {
                "id": "blue-a",
                "activated": True,
                "matches": [
                    {"role": "red", "red_team_id": "blue-a", "lanes": _lanes(solved=0)},
                    {
                        "role": "observer",
                        "red_team_id": "red-a",
                        "lanes": copy.deepcopy(red_lanes),
                    },
                ],
            },
        ]
    }


def test_team_checkpoints_accept_the_expected_projection() -> None:
    _assert_team_checkpoints(_page(), {"team_id": "red-a"}, {"team_id": "blue-a"})


def test_team_checkpoints_reject_an_observer_with_different_lanes() -> None:
    page = _page()
    observer = next(match for match in page["teams"][1]["matches"] if match["role"] == "observer")
    observer["lanes"][0]["solved"] = 0
    with pytest.raises(AssertionError, match="observer"):
        _assert_team_checkpoints(page, {"team_id": "red-a"}, {"team_id": "blue-a"})


def test_team_checkpoints_reject_a_solved_observer_own_lane() -> None:
    page = _page()
    own = next(match for match in page["teams"][1]["matches"] if match["role"] == "red")
    own["lanes"] = _lanes(solved=1)
    with pytest.raises(AssertionError):
        _assert_team_checkpoints(page, {"team_id": "red-a"}, {"team_id": "blue-a"})


def test_team_checkpoints_reject_a_wrong_award_total() -> None:
    page = _page()
    page["teams"][0]["matches"][0]["lanes"][1]["goals"][0]["points"] = 0
    with pytest.raises(AssertionError):
        _assert_team_checkpoints(page, {"team_id": "red-a"}, {"team_id": "blue-a"})


class FakeProgressClient:
    def __init__(self, items: dict[str, dict]) -> None:
        self.items = items

    def get(self, path: str) -> dict:
        assignment_id = path.rsplit("/", 2)[-2]
        return self.items[assignment_id]


def test_contestant_progress_accepts_first_objective_only() -> None:
    client = FakeProgressClient(
        {
            "a0": {"solved": 1, "score": 100, "items": [
                {"number": 1, "solved": True}, {"number": 2, "solved": False}]},
            "a1": {"solved": 1, "score": 100, "items": [
                {"number": 1, "solved": True}, {"number": 2, "solved": False}]},
            "a2": {"solved": 1, "score": 100, "items": [{"number": 1, "solved": True}]},
        }
    )
    _assert_contestant_progress(
        client,
        [{"assignment_id": "a0", "ordinal": 0}, {"assignment_id": "a1", "ordinal": 1},
         {"assignment_id": "a2", "ordinal": 2}],
    )


def test_contestant_progress_rejects_a_second_solve() -> None:
    client = FakeProgressClient(
        {"a0": {"solved": 2, "score": 300, "items": [
            {"number": 1, "solved": True}, {"number": 2, "solved": True}]}}
    )
    with pytest.raises(AssertionError):
        _assert_contestant_progress(client, [{"assignment_id": "a0", "ordinal": 0}])
