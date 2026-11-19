"""Evidence collected by the live worker-lab suites.

The runner records what it actually observed; the acceptance assessors only
check completeness, never the truth of the supplier's claims. Keep one class so
the multi-host and deployment suites write the same shape.
"""

from __future__ import annotations

import json
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]


class Evidence:
    """What each worker and the platform were actually seen to do in this run."""

    def __init__(self, run_id: str):
        commit = subprocess.run(
            ["git", "rev-parse", "HEAD"], cwd=ROOT, capture_output=True, text=True
        ).stdout.strip()
        dirty = subprocess.run(
            ["git", "status", "--porcelain"], cwd=ROOT, capture_output=True, text=True
        ).stdout.strip()
        # A commit only identifies what ran if nothing on top of it was modified.
        self.data = {
            "run_id": run_id,
            "commit": commit,
            "tree_clean": not dirty,
            "workers": {},
            "checks": {},
        }

    def worker(self, name: str, **identity) -> dict:
        record = self.data["workers"].setdefault(name, {"name": name, "checks": {}})
        record.update(identity)
        return record["checks"]

    def passed(self, check: str) -> None:
        self.data["checks"][check] = "passed"

    def document(self) -> dict:
        return dict(self.data, workers=list(self.data["workers"].values()))

    def write(self, path: Path) -> None:
        path.write_text(json.dumps(self.document(), indent=2))
