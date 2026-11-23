"""Bounded NDJSON observation export, shared by every suite that reads it.

One snapshot is fetched as chunks; each chunk is zero or more ``event`` frames
followed by exactly one ``checkpoint`` frame. A ``complete`` checkpoint ends
the snapshot. Otherwise ``next_cursor`` must advance inside the *same*
snapshot: a cursor issued for one assignment, a tampered cursor, a changed
snapshot and a repeated event position are protocol errors, not empty results.
"""

from __future__ import annotations

import json
import urllib.parse

from .api import APIClient

# The server bounds one snapshot to this many pages; exhausting it without a
# complete checkpoint is a failure, not a slow export.
PAGE_BUDGET = 4096


def export_path(
    assignment_id: str, *, cursor: str = "", generation: int | None = None
) -> str:
    path = (
        f"/v1/assignments/{urllib.parse.quote(assignment_id, safe='')}"
        "/observations/export"
    )
    query: dict[str, str] = {}
    if cursor:
        query["cursor"] = cursor
    if generation is not None:
        query["generation"] = str(generation)
    return path + ("?" + urllib.parse.urlencode(query) if query else "")


def read_chunk(
    client: APIClient,
    assignment_id: str,
    *,
    cursor: str = "",
    generation: int | None = None,
    missing_ok: bool = False,
):
    """Read one chunk as ``(events, checkpoint)``.

    ``missing_ok`` returns ``None`` for 404 (capture not committed yet), which
    is how a caller distinguishes "retry later" from a truncated stream.
    """
    response = client.transport.request(
        "GET",
        client.base_url + export_path(assignment_id, cursor=cursor, generation=generation),
        {},
        None,
    )
    if response.status == 404 and missing_ok:
        return None
    assert response.status == 200, (
        f"HTTP {response.status}: {response.body.decode(errors='replace')}"
    )
    assert response.headers.get("Content-Type", "").startswith("application/x-ndjson"), (
        "export must be NDJSON"
    )
    events: list[dict] = []
    checkpoint = None
    for line in response.body.decode().splitlines():
        if not line.strip():
            continue
        frame = json.loads(line)
        assert checkpoint is None, "export emitted data after its checkpoint"
        if frame["type"] == "event":
            events.append(frame)
        elif frame["type"] == "checkpoint":
            checkpoint = frame
        else:
            raise AssertionError("unknown export frame")
    assert checkpoint is not None and checkpoint["count"] == len(events)
    return events, checkpoint


def export_status(
    client: APIClient, assignment_id: str, cursor: str = "", generation: int | None = None
) -> int:
    response = client.transport.request(
        "GET",
        client.base_url + export_path(assignment_id, cursor=cursor, generation=generation),
        {},
        None,
    )
    return response.status


class ExportStream:
    """Drain one snapshot chunk by chunk, yielding event frames without keeping them.

    Same protocol checks as ``export_snapshot``. A real run exports tens of millions of bytes per
    generation; holding every parsed frame at once exhausted a 31 GiB host (an OOM kill of the test
    process at 9 GiB resident), so callers that only need to count or project events use this.
    ``checkpoint`` and ``count`` are available once the stream has been drained.
    """

    def __init__(self, client: APIClient, assignment_id: str, generation: int = 0, *, budget: int = PAGE_BUDGET):
        self.client, self.assignment_id, self.generation, self.budget = client, assignment_id, generation, budget
        self.checkpoint = None
        self.count = 0

    def __iter__(self):
        cursor = ""
        snapshot = None
        positions: set[tuple[int, int]] = set()
        for _ in range(self.budget):
            batch, checkpoint = read_chunk(
                self.client, self.assignment_id, cursor=cursor, generation=self.generation
            )
            if snapshot is None:
                snapshot = checkpoint["snapshot"]
            assert checkpoint["snapshot"] == snapshot, (
                "export snapshot changed while following cursors"
            )
            for frame in batch:
                position = (frame["sequence"], frame["offset"])
                assert position not in positions, "export repeated an event position"
                positions.add(position)
            self.count += len(batch)
            yield from batch
            if checkpoint["complete"]:
                self.checkpoint = checkpoint
                return
            next_cursor = checkpoint.get("next_cursor")
            assert batch and next_cursor and next_cursor != cursor, (
                "incomplete export made no progress"
            )
            cursor = next_cursor
        raise AssertionError("export exceeded the bounded snapshot page budget")


def export_snapshot(
    client: APIClient,
    assignment_id: str,
    generation: int = 0,
    *,
    budget: int = PAGE_BUDGET,
):
    """Drain the bounded protocol from the first chunk and return every event."""
    stream = ExportStream(client, assignment_id, generation, budget=budget)
    events = list(stream)
    return events, stream.checkpoint


def drain_with_cursor(
    client: APIClient,
    assignment_id: str,
    cursor: str,
    *,
    snapshot: dict,
    generation: int = 0,
    budget: int = PAGE_BUDGET,
) -> dict:
    """Continue from ``cursor``, proving stable snapshot and forward-only positions."""
    positions: set[tuple[int, int]] = set()
    for _ in range(budget):
        batch, checkpoint = read_chunk(
            client, assignment_id, cursor=cursor, generation=generation
        )
        assert checkpoint["snapshot"] == snapshot, "cursor continuation changed the snapshot"
        for frame in batch:
            position = (frame["sequence"], frame["offset"])
            assert position not in positions, "cursor continuation repeated an event position"
            positions.add(position)
        if checkpoint["complete"]:
            return checkpoint
        next_cursor = checkpoint.get("next_cursor")
        assert batch and next_cursor and next_cursor != cursor, (
            "cursor continuation made no progress"
        )
        cursor = next_cursor
    raise AssertionError("cursor continuation exceeded the bounded page budget")
