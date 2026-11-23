"""Unit tests for the shared bounded export protocol (no Docker required)."""

import json

import pytest

from tests.e2e.harness.api import APIClient, Response
from tests.e2e.harness.export import (
    ExportStream,
    drain_with_cursor,
    export_path,
    export_snapshot,
    export_status,
    read_chunk,
)


class RecordingTransport:
    def __init__(self, pages):
        self.pages = list(pages)
        self.urls = []

    def request(self, method, url, headers, body):
        self.urls.append(url)
        status, frames = self.pages.pop(0)
        body = b"".join(json.dumps(frame).encode() + b"\n" for frame in frames)
        return Response(status, {"Content-Type": "application/x-ndjson"}, body)


def client_with(pages):
    transport = RecordingTransport(pages)
    return APIClient("http://sysfield.test", transport), transport


def event(sequence, offset):
    return {"type": "event", "sequence": sequence, "offset": offset}


def checkpoint(snapshot, *, complete, count, next_cursor=""):
    return {
        "type": "checkpoint",
        "snapshot": snapshot,
        "complete": complete,
        "count": count,
        "next_cursor": next_cursor,
    }


def test_export_path_quotes_the_assignment_and_orders_the_query():
    path = export_path("cf-1/assign", cursor="next cursor", generation=2)
    assert path.startswith("/v1/assignments/cf-1%2Fassign/observations/export?")
    assert "cursor=next+cursor" in path and "generation=2" in path


def test_snapshot_follows_every_cursor_inside_one_snapshot():
    client, transport = client_with(
        [
            (200, [event(1, 0), checkpoint("snap", complete=False, count=1, next_cursor="c2")]),
            (200, [event(2, 10), checkpoint("snap", complete=True, count=1)]),
        ]
    )
    events, final = export_snapshot(client, "assignment", generation=7)
    assert [frame["sequence"] for frame in events] == [1, 2]
    assert final["complete"] and final["snapshot"] == "snap"
    assert "generation=7" in transport.urls[0]
    assert "cursor=c2" in transport.urls[1]


def test_snapshot_rejects_a_changed_snapshot():
    client, _ = client_with(
        [
            (200, [event(1, 0), checkpoint("one", complete=False, count=1, next_cursor="c2")]),
            (200, [event(2, 10), checkpoint("two", complete=True, count=1)]),
        ]
    )
    with pytest.raises(AssertionError, match="snapshot changed"):
        export_snapshot(client, "assignment")


def test_snapshot_rejects_repeated_event_positions():
    client, _ = client_with(
        [
            (200, [event(1, 0), checkpoint("snap", complete=False, count=1, next_cursor="c2")]),
            (200, [event(1, 0), checkpoint("snap", complete=True, count=1)]),
        ]
    )
    with pytest.raises(AssertionError, match="repeated an event position"):
        export_snapshot(client, "assignment")


def test_snapshot_rejects_a_cursor_that_does_not_advance():
    client, _ = client_with(
        [
            (200, [event(1, 0), checkpoint("snap", complete=False, count=1, next_cursor="same")]),
            (200, [event(2, 1), checkpoint("snap", complete=False, count=1, next_cursor="same")]),
        ]
    )
    with pytest.raises(AssertionError, match="made no progress"):
        export_snapshot(client, "assignment")


def test_missing_archive_is_optional_only_when_requested():
    client, _ = client_with([(404, []), (404, [])])
    assert read_chunk(client, "assignment", missing_ok=True) is None
    with pytest.raises(AssertionError, match="HTTP 404"):
        read_chunk(client, "assignment")


def test_a_non_ndjson_response_is_rejected():
    class WrongType(RecordingTransport):
        def request(self, method, url, headers, body):
            return Response(200, {"Content-Type": "application/json"}, b"{}")

    client = APIClient("http://sysfield.test", WrongType([]))
    with pytest.raises(AssertionError, match="must be NDJSON"):
        read_chunk(client, "assignment")


def test_export_status_returns_the_raw_status_without_asserting():
    client, transport = client_with([(403, [])])
    assert export_status(client, "assignment", generation=None) == 403
    assert "generation=" not in transport.urls[0]


def test_drain_with_cursor_requires_the_callers_snapshot():
    client, _ = client_with(
        [
            (200, [event(3, 20), checkpoint("other", complete=True, count=1)]),
        ]
    )
    with pytest.raises(AssertionError, match="changed the snapshot"):
        drain_with_cursor(client, "assignment", "c2", snapshot={"id": "snap"})


def test_a_stream_yields_frames_chunk_by_chunk_without_keeping_them():
    client, transport = client_with(
        [
            (200, [event(1, 0), event(1, 5), checkpoint("snap", complete=False, count=2, next_cursor="c2")]),
            (200, [event(2, 10), checkpoint("snap", complete=True, count=1)]),
        ]
    )
    stream = ExportStream(client, "assignment", generation=7)
    seen = []
    for frame in stream:
        seen.append((frame["sequence"], frame["offset"]))
        # Only the chunk in flight is held; nothing accumulates on the stream itself.
        assert not any(isinstance(value, list) and len(value) > 2 for value in vars(stream).values())
    assert seen == [(1, 0), (1, 5), (2, 10)]
    assert stream.checkpoint["complete"] is True and stream.count == 3
    assert len(transport.urls) == 2 and "generation=7" in transport.urls[0]


def test_a_stream_keeps_the_protocol_checks_of_a_snapshot():
    client, _ = client_with([(200, [event(1, 0), checkpoint("a", complete=False, count=1, next_cursor="c2")]),
                             (200, [event(2, 0), checkpoint("b", complete=True, count=1)])])
    with pytest.raises(AssertionError, match="snapshot changed"):
        list(ExportStream(client, "assignment"))
    client, _ = client_with([(200, [event(1, 0), checkpoint("a", complete=False, count=1, next_cursor="c2")]),
                             (200, [event(1, 0), checkpoint("a", complete=True, count=1)])])
    with pytest.raises(AssertionError, match="repeated an event position"):
        list(ExportStream(client, "assignment"))


def test_the_checkpoint_is_not_available_until_the_stream_is_drained():
    client, _ = client_with([(200, [event(1, 0), checkpoint("snap", complete=True, count=1)])])
    stream = ExportStream(client, "assignment")
    assert stream.checkpoint is None
    list(stream)
    assert stream.checkpoint["count"] == 1
