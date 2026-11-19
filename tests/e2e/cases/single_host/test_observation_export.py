"""Canonical export through real auth/proxy while Loki is unavailable."""
import json

from tests.e2e.harness.export import export_status, read_chunk
from tests.e2e.harness.observability import (
    docker,
    emit_probe,
    find_file_event,
    service_id,
    wait_until,
)
from tests.e2e.support.observability import observed  # noqa: F401 — pytest fixture import


def test_authorized_archive_export_survives_loki_outage(observed):
    stack = observed.stack
    team, other = observed.teams[:2]
    loki = service_id(stack, "loki")
    docker("stop", "--time", "5", loki)
    proof = {"complete": False, "loki_stopped": True}
    output = stack.artifact_dir / "archive-export-proof.json"
    try:
        marker, started = emit_probe(team.container)
        wait_until(
            "new source marker in committed archive",
            lambda: find_file_event(
                observed.files, team.topology, marker, "process_exec"
            ),
            timeout=60,
        )
        cursor = ""
        snapshot = None
        seen = set()
        found = False
        chunks = 0
        raw_bytes = 0
        while True:
            events, checkpoint = read_chunk(
                team.client, team.assignment, cursor=cursor
            )
            if snapshot is None:
                snapshot = checkpoint["snapshot"]
            assert snapshot == checkpoint["snapshot"]
            for frame in events:
                identity = (frame["sequence"], frame["offset"])
                assert identity not in seen
                seen.add(identity)
                raw = json.dumps(frame["event"])
                raw_bytes += len(raw)
                if marker in raw:
                    found = True
            chunks += 1
            assert chunks <= 100
            if checkpoint["complete"]:
                break
            assert checkpoint["next_cursor"] != cursor
            cursor = checkpoint["next_cursor"]
        assert found and seen
        # The proxy and assignment authorization still apply while Loki is down.
        assert export_status(other.client, team.assignment) == 403
        proof.update(
            complete=True,
            chunks=chunks,
            records=len(seen),
            event_json_bytes=raw_bytes,
            marker_present=True,
            other_team_denied=True,
        )
    finally:
        docker("start", loki)
        output.write_text(json.dumps(proof, indent=2))
