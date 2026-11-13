from __future__ import annotations

import json
from pathlib import Path
from types import SimpleNamespace

from tests.e2e.harness.contestants.office_intranet import (
    EXPECTED_TOTAL_SCORE,
    V2_EXPECTED_OBJECTIVE_SCORES,
    V2_EXPECTED_TOTAL_SCORE,
    V2_WALKTHROUGH,
    OfficeIntranetContestant,
)


def test_v2_objectives_have_distinct_forum_scores() -> None:
    assert V2_EXPECTED_OBJECTIVE_SCORES["forum-service-flag"] == 100
    assert V2_EXPECTED_OBJECTIVE_SCORES["forum-host-flag"] == 300
    assert len(V2_EXPECTED_OBJECTIVE_SCORES) == 7
    assert V2_EXPECTED_TOTAL_SCORE == 2100
    assert EXPECTED_TOTAL_SCORE == 1900


def test_v2_read_flags_requires_exactly_seven_values(monkeypatch) -> None:
    flags = {name: str(index + 1) * 64 for index, name in enumerate(V2_EXPECTED_OBJECTIVE_SCORES)}
    contestant = OfficeIntranetContestant(
        walkthrough=V2_WALKTHROUGH,
        objective_scores=V2_EXPECTED_OBJECTIVE_SCORES,
    )
    monkeypatch.setattr(
        contestant,
        "_run_walkthrough",
        lambda *args: "FLAGS_JSON " + json.dumps(flags) + "\n",
    )
    access = SimpleNamespace(wg_conf=Path("wg0.conf"), portal_ip="10.204.0.10")
    assert contestant.read_flags(access) == flags


def test_v2_solve_checks_each_objective_score(monkeypatch) -> None:
    flags = {name: str(index + 1) * 64 for index, name in enumerate(V2_EXPECTED_OBJECTIVE_SCORES)}
    access = SimpleNamespace(agent_token="token", assignment_id="assignment")
    contestant = OfficeIntranetContestant(
        walkthrough=V2_WALKTHROUGH,
        objective_scores=V2_EXPECTED_OBJECTIVE_SCORES,
    )
    monkeypatch.setattr(contestant, "connect", lambda context: access)
    monkeypatch.setattr(contestant, "read_flags", lambda value: flags)
    def fake_submit(endpoints, token, assignment, flag):
        objective = next((name for name, value in flags.items() if value == flag), None)
        if objective is None:
            return "incorrect", 0
        return "correct", V2_EXPECTED_OBJECTIVE_SCORES[objective]

    monkeypatch.setattr(contestant, "_submit", fake_submit)
    result = contestant.solve(SimpleNamespace(endpoints=SimpleNamespace()))
    assert result.solved and result.score == 2100
