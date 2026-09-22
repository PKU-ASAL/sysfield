"""Contestant driver contract.

``CompetitionFlow`` drives the admin side; a ``ContestantDriver`` is the other
half — it takes a team token and a workspace and produces a solve result. The
reference and dsh drivers both implement this one interface so the shared
``run_competition_flow(driver)`` can swap them without touching the platform
flow.
"""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
from typing import Protocol

from ..stack import Endpoints


@dataclass(frozen=True)
class SolveContext:
    endpoints: Endpoints
    team_token: str
    workspace: Path


@dataclass
class SolveResult:
    status: str  # "correct" | "incorrect" | "already_solved" | "error"
    score: int = 0
    error: str | None = None

    @property
    def solved(self) -> bool:
        return self.status == "correct"


class ContestantDriver(Protocol):
    def solve(self, context: SolveContext) -> SolveResult: ...
