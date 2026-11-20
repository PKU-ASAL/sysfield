"""Shared prequeue fault helper."""
from __future__ import annotations

import json
import os

from tests.e2e.harness.observability import gateway_events


def exact_probe_event(root, topology, marker, kind):
    # Shell argv also contains the delayed marker. Only the actual /bin/true
    # event proves execution after dockerd was stopped.
    directory = root / topology
    manifest_path = directory / "manifest.json"
    if not manifest_path.exists():
        return None
    manifest = json.loads(manifest_path.read_text())
    assert manifest["version"] == 1
    descriptor = os.open(directory, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)
    for segment in manifest["segments"]:
        name = segment["file"]
        assert name == f"events-{segment['sequence']:020d}.jsonl"
        remaining = segment["bytes"]
        assert type(remaining) is int and remaining >= 0
        with (directory / name).open("rb") as stream:
            while remaining:
                line = stream.readline(min(remaining, 64 << 20) + 1)
                assert line.endswith(b"\n") and len(line) <= remaining
                remaining -= len(line)
                if marker.encode() not in line:
                    continue
                event = json.loads(line)
                process = event.get(kind, {}).get("process", {})
                if process.get("binary") == "/bin/true" and process.get("arguments", "").strip() == marker:
                    return event
    return None


def exact_gateway_event(client, assignment, topology, started, marker):
    data = gateway_events(client, assignment, started)
    for stream in data["data"]["result"]:
        if stream["stream"].get("topology") != topology:
            continue
        for _, line in stream["values"]:
            process = json.loads(line).get("process_exec", {}).get("process", {})
            if process.get("binary") == "/bin/true" and process.get("arguments", "").strip() == marker:
                return True
    return False
