"""Full offensive simulation: red attack/reset, blue telemetry, archive and cleanup."""

import json
import os
from pathlib import Path
import urllib.parse
import pytest

from tests.e2e.harness.api import APIClient
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.contestants.reference import ReferenceContestant
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.observability import emit_probe, gateway_events, has_loki_event, topology_container, wait_until
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack

ROOT = Path(__file__).resolve().parents[2]
FIXTURE = os.path.join(os.path.dirname(__file__), "fixtures", "campaign-offensive.yaml")
pytestmark = pytest.mark.skipif(not os.environ.get("SYSBOX_IMAGE"), reason="requires explicit verified SYSBOX_IMAGE")


def _export_chunk(client: APIClient, assignment: str, cursor: str = "", generation: int | None = None):
    path = f"/v1/assignments/{urllib.parse.quote(assignment, safe='')}/observations/export"
    query = {}
    if cursor:
        query["cursor"] = cursor
    if generation is not None:
        query["generation"] = str(generation)
    if query:
        path += "?" + urllib.parse.urlencode(query)
    events, checkpoint = [], None
    with client.transport._opener.open(client.base_url + path, timeout=35) as response:
        assert response.headers.get_content_type() == "application/x-ndjson"
        for line in response:
            frame = json.loads(line)
            assert checkpoint is None
            if frame["type"] == "event":
                events.append(frame)
            elif frame["type"] == "checkpoint":
                checkpoint = frame
            else:
                raise AssertionError("unknown export frame")
    assert checkpoint is not None and checkpoint["count"] == len(events)
    return events, checkpoint


def _export_snapshot(client: APIClient, assignment: str, generation: int):
    """Drain the real bounded export protocol; one chunk need not be complete."""
    cursor = ""
    snapshot = None
    events = []
    positions = set()
    for _ in range(4096):
        batch, checkpoint = _export_chunk(client, assignment, cursor=cursor,
                                          generation=generation)
        if snapshot is None:
            snapshot = checkpoint["snapshot"]
        assert checkpoint["snapshot"] == snapshot, "export snapshot changed while following cursors"
        for frame in batch:
            position = (frame["sequence"], frame["offset"])
            assert position not in positions, "export repeated an event position"
            positions.add(position)
        events.extend(batch)
        if checkpoint["complete"]:
            return events, checkpoint
        next_cursor = checkpoint.get("next_cursor")
        assert batch and next_cursor and next_cursor != cursor, "incomplete export made no progress"
        cursor = next_cursor
    raise AssertionError("export exceeded bounded snapshot page budget")


def _wait_assignment(client, assignment_id, generation=None, timeout=300):
    def ready():
        rows = client.get("/v1/contestant/me")["assignments"]
        row = next(r for r in rows if r["assignment_id"] == assignment_id)
        if row.get("outcome") == "failed":
            raise AssertionError(row.get("failure_message", "assignment failed"))
        return row if row.get("outcome") == "ready" and (generation is None or row.get("generation") == generation) else None
    return wait_until("assignment ready", ready, timeout=timeout)


def test_real_offensive_simulation_full_lifecycle(tmp_path):
    stack = Stack.create(tmp_path / "stack", profiles=("access", "observe"))
    flow = None
    try:
        endpoints = stack.start()
        admin = AdminSession().login(endpoints)
        flow = CompetitionFlow(admin, Report(), load_fixture(Path(FIXTURE)), scenario_root=ROOT / "campaigns/scenarios", ready_timeout=900, absence_probe=CleanupAssertions.for_stack(stack).verify)
        prepared = flow.prepare()
        flow.open()
        rows = flow.wait_ready()
        assert len(rows) == 2
        row = next(item for item in rows if item["team_id"] == prepared.teams[0]["team_id"])
        assignment = row["assignment_id"]
        red = team_session(endpoints, prepared.teams[0]["team_token"])
        blue = team_session(endpoints, prepared.teams[1]["team_token"])

        contestant = ReferenceContestant(ready_timeout=900)
        access = contestant.connect(SolveContext(endpoints, prepared.teams[0]["team_token"], tmp_path / "red"))
        old_flag = contestant.read_flag(access)
        submit = APIClient(endpoints.web, red.transport)
        submit_result = submit.post_bearer(f"/v1/contestant/assignments/{assignment}/submit", {"flag": old_flag}, access.agent_token)
        assert submit_result["status"] == "correct" and submit_result["score_delta"] > 0
        duplicate = submit.post_bearer(f"/v1/contestant/assignments/{assignment}/submit", {"flag": old_flag}, access.agent_token)
        assert duplicate["score_delta"] == 0

        topology = row["topology_name"]
        marker, started = emit_probe(topology_container(topology))
        def telemetry_seen():
            process = gateway_events(blue, assignment, started, kind="process_exec")
            if has_loki_event(process, topology, marker, kind="process_exec"):
                return True
            kprobe = gateway_events(blue, assignment, started, kind="process_kprobe")
            return (
                has_loki_event(kprobe, topology, marker, kind="process_kprobe", function="security_file_open")
                or has_loki_event(kprobe, topology, marker, kind="process_kprobe", function="tcp_connect")
            )

        assert wait_until("blue telemetry marker", telemetry_seen, timeout=90)
        reset = red.reset_environment(assignment, timeout=900)
        assert reset["status"] == "succeeded"
        generations = blue.get(f"/v1/assignments/{assignment}/observations/generations")["generations"]
        assert {entry["generation"] for entry in generations} >= {0, 1}

        archived, checkpoint = _export_snapshot(blue, assignment, generation=0)
        assert checkpoint["complete"] and any(marker in json.dumps(frame) for frame in archived)

        new_access = contestant.connect(SolveContext(endpoints, prepared.teams[0]["team_token"], tmp_path / "red-after-reset"))
        assert new_access.assignment_id == assignment
        new_flag = contestant.read_flag(new_access)
        assert new_flag != old_flag
        current = red.get("/v1/contestant/me")["assignments"]
        current_topology = next(row["topology_name"] for row in current if row["assignment_id"] == assignment)
        marker_g1, started_g1 = emit_probe(topology_container(current_topology))
        stream_g1 = blue.get(f"/v1/assignments/{assignment}/observations/stream?generation=1&start={started_g1}&end={started_g1 + 120_000_000_000}&limit=200")
        assert stream_g1["status"] == "success"

        def export_g1_contains_marker():
            events_g1, checkpoint_g1 = _export_snapshot(blue, assignment, generation=1)
            return checkpoint_g1["complete"] and any(marker_g1 in json.dumps(frame) for frame in events_g1)

        assert wait_until("G1 archive export marker", export_g1_contains_marker, timeout=90)
        stale = submit.post_bearer(f"/v1/contestant/assignments/{assignment}/submit", {"flag": old_flag}, new_access.agent_token)
        assert stale["status"] != "correct" and stale["score_delta"] == 0
        second = submit.post_bearer(f"/v1/contestant/assignments/{assignment}/submit", {"flag": new_flag}, new_access.agent_token)
        assert second["status"] == "already_solved" and second["score_delta"] == 0

        flow.archive()
        flow.wait_cleanup()
        assert CleanupAssertions.for_stack(stack).verify(flow.campaign_id).clean
    finally:
        if flow is not None:
            flow.best_effort_cleanup()
        stack.stop()
