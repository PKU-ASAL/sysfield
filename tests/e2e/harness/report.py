"""Named-stage report with secret redaction.

Every E2E step wraps its work in a named stage; the report records duration and
a sanitized error so team tokens, agent credentials, flags and WireGuard keys
never reach a log or a human-readable summary. Redaction is pattern-based over
the token formats sysfield actually issues (see internal/app/credentials and
internal/adapter/httpapi/oauth.go), so a leaked secret is masked regardless of
which layer wrote it.
"""

from __future__ import annotations

import re
import time
from contextlib import contextmanager
from dataclasses import dataclass
from typing import Iterator

# Ordered most-specific first: a team token starts with cf_team_ and must not be
# swallowed by the generic cf_ credential pattern below it.
_SECRET_PATTERNS: tuple[tuple[re.Pattern[str], str], ...] = (
    (re.compile(r"invite_[A-Za-z0-9_-]{43}"), "[activation-invitation]"),
    (re.compile(r"cf_team_[A-Za-z0-9_-]{20,}"), "[team-token]"),
    (re.compile(r"\bcf_[A-Za-z0-9_-]{43}\b"), "[api-token]"),
    (re.compile(r"(?<![0-9a-fA-F])[0-9a-fA-F]{64}(?![0-9a-fA-F])"), "[flag]"),
    (re.compile(r"\b[A-Za-z0-9+/]{43}=(?![A-Za-z0-9+/])"), "[wg-key]"),
)


def sanitize(text: str) -> str:
    for pattern, replacement in _SECRET_PATTERNS:
        text = pattern.sub(replacement, text)
    return text


@dataclass
class Stage:
    name: str
    duration: float = 0.0
    error: str | None = None


class Report:
    def __init__(self) -> None:
        self.stages: list[Stage] = []

    @contextmanager
    def stage(self, name: str) -> Iterator[None]:
        entry = Stage(name=name)
        started = time.monotonic()
        try:
            yield
        except Exception as exc:  # noqa: BLE001 - the report is the boundary, never the fixer
            entry.duration = time.monotonic() - started
            entry.error = sanitize(str(exc))
            self.stages.append(entry)
            raise
        else:
            entry.duration = time.monotonic() - started
            self.stages.append(entry)

    def failed(self) -> bool:
        return any(s.error is not None for s in self.stages)

    def to_dict(self) -> dict:
        return {
            "stages": [
                {"name": s.name, "duration_s": round(s.duration, 3), "error": s.error}
                for s in self.stages
            ]
        }
