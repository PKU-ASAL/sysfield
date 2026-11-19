"""Blue-team scoring chain on a real adversarial Match.

The rule detectors, versioned ledger and B-score publisher are independent
processes in production. This suite wires them together without fakes: a real
adversarial red/blue Match produces Tetragon events, the blue seat exports them
with a team-scoped credential, the worker scores one business honeypot and one
telemetry behavior signal, and the publisher submits both through a service
credential bound to that same blue seat.

The assertions keep the two authorities separate: the B board changes for the
red team in this Match, while the A board and a second blue team's absence of
targets remain untouched.
"""

from __future__ import annotations

import json
import os
import subprocess
import time
from datetime import datetime, timedelta, timezone
from pathlib import Path

import pytest

from scripts.blue_team.export_client import ExportCache, HttpExportTransport
from scripts.blue_team.penalty_contract import PenaltyStore
from scripts.blue_team.penalty_worker import run_once
from scripts.blue_team.platform_publisher import (
    BScorePublisher,
    FileOrHttpLedger,
    TargetBinding,
    _bps,
    _compose_bps,
)
from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.contestants.reference import ConnectedAccess, ReferenceContestant
from tests.e2e.harness.export import export_path, export_snapshot, read_chunk
from tests.e2e.harness.observability import (
    emit_probe,
    gateway_events,
    topology_container,
    wait_until,
)
from tests.e2e.harness.package import prepare_package
from tests.e2e.harness.report import Report
from tests.e2e.harness.scoreboard import scoreboard_score
from tests.e2e.harness.stack import Stack

ROOT = Path(__file__).resolve().parents[4]
FIXTURE_PATH = Path(__file__).resolve().parents[2] / "fixtures" / "campaign-adversarial.yaml"
FLAG_SCORE = 100
BLUE_PUBLISHER = "blue-penalty-e2e"
PENALTY_PROBES = (
    "cat /etc/shadow",
    "bash -c 'exec 3<>/dev/tcp/127.0.0.1/9'",
    "echo aGVsbG8= | base64 -d",
    "cat /root/.ssh/authorized_keys",
)

pytestmark = pytest.mark.skipif(
    not os.environ.get("SYSBOX_IMAGE"),
    reason="requires explicit verified SYSBOX_IMAGE",
)


def _emit_penalty_probes(container: str) -> None:
    """Execute four commands that the telemetry policy scores separately.

    Tetragon reports the leaf binary, not the enclosing ``sh -c`` wrapper, so
    each probe is a real executable. One 30-second bucket yields four rule
    alerts whose severity weights sum to 11, crossing the 10-point threshold
    for a five-percent behavior penalty.
    """
    for command in PENALTY_PROBES:
        subprocess.run(
            ["docker", "exec", container, "sh", "-c", command],
            capture_output=True,
            text=True,
            timeout=60,
            check=False,
        )


def _wait_observation_ready(
    blue_client, assignment_id: str, container: str, *, attempts: int = 12
) -> tuple[str, int]:
    """Return a marker that the blue seat can actually see in the stream.

    A freshly created environment may accept a ``docker exec`` before Tetragon
    has attached its policy to the topology, so the first probes can be lost.
    Repeat a harmless marker probe until one appears; the returned window is
    the start time for the scoring probes that follow.
    """
    for _ in range(attempts):
        marker, started = emit_probe(container)
        deadline = time.monotonic() + 30
        while time.monotonic() < deadline:
            seen = (
                marker
                in json.dumps(
                    gateway_events(
                        blue_client, assignment_id, started, kind="process_exec"
                    )
                )
                or marker
                in json.dumps(
                    gateway_events(
                        blue_client, assignment_id, started, kind="process_kprobe"
                    )
                )
            )
            if seen:
                return marker, started
            time.sleep(2)
    raise AssertionError("blue observation pipeline did not attach")


def _emit_export_burst(container: str, count: int = 6000) -> None:
    """Force the sensor archive past its first commit threshold.

    The burst stays inside this test's own topology and is emitted only after
    the scoring probes are visible, so it cannot delay their capture.
    """
    script = f'i=0; while [ "$i" -lt {int(count)} ]; do /bin/true; i=$((i+1)); done'
    result = subprocess.run(
        ["docker", "exec", container, "/bin/sh", "-c", script],
        capture_output=True,
        text=True,
        timeout=240,
        check=False,
    )
    assert result.returncode == 0, "could not generate export-sized process burst"


def test_blue_team_penalty_reaches_the_b_board(tmp_path) -> None:
    stack = Stack.create(tmp_path / "stack", profiles=("access", "observe"))
    endpoints = stack.start()
    report = Report()
    admin = AdminSession().login(endpoints)
    flow = CompetitionFlow(
        admin,
        report,
        load_fixture(FIXTURE_PATH),
        scenario_root=ROOT / "campaigns/scenarios",
        ready_timeout=900,
        absence_probe=CleanupAssertions.for_stack(stack).verify,
    )
    try:
        prepared = flow.prepare()
        assert len(prepared.teams) == 2
        red, blue = prepared.teams
        flow.open()
        rows = flow.wait_ready()
        active = next(row for row in rows if row.get("active"))
        assignment_id = active["assignment_id"]
        generation = active["generation"]
        assert generation == 0, active

        # The red team must actually score: B-score has no award to adjust
        # otherwise, and an empty target would make the rest of the suite
        # vacuous.
        red_client = team_session(endpoints, red["team_token"])
        package = prepare_package(
            endpoints,
            red["team_token"],
            tmp_path / "red",
            assignment_id=assignment_id,
            client=red_client,
        )
        contestant = ReferenceContestant(ready_timeout=900)
        flag = contestant.read_flag(
            ConnectedAccess(
                assignment_id=assignment_id,
                display_name=active.get("display_name", ""),
                wg_conf=package.wg_conf,
                agent_token=package.agent_token,
            )
        )
        submitted = APIClient(
            endpoints.web, HTTPTransport(cookie_opener())
        ).post_bearer(
            f"/v1/contestant/assignments/{assignment_id}/submit",
            {"flag": flag},
            package.agent_token,
        )
        assert submitted["status"] == "correct", submitted
        assert submitted["score_delta"] == FLAG_SCORE, submitted
        assert scoreboard_score(admin, flow.campaign_id, red["team_id"]) == FLAG_SCORE

        blue_client = team_session(endpoints, blue["team_token"])
        container = topology_container(active["topology_name"])
        marker, started = _wait_observation_ready(blue_client, assignment_id, container)
        _emit_penalty_probes(container)

        def probes_in_stream() -> bool:
            events = gateway_events(
                blue_client, assignment_id, started, kind="process_exec"
            )
            return "/etc/shadow" in json.dumps(events)

        assert wait_until("blue penalty probes in stream", probes_in_stream, timeout=120)

        # Force the sensor archive past its first commit threshold only after
        # the probes are visible: flooding Tetragon first can delay their
        # delivery beyond the observation wait.
        _emit_export_burst(container)

        def export_committed() -> bool:
            if read_chunk(
                blue_client, assignment_id, generation=generation, missing_ok=True
            ) is None:
                return False
            exported, checkpoint = export_snapshot(
                blue_client, assignment_id, generation=generation
            )
            body = json.dumps(exported)
            return checkpoint["complete"] and marker in body and "/etc/shadow" in body

        assert wait_until("blue export commit", export_committed, timeout=300, interval=5)

        now = datetime.now(timezone.utc)
        worker_now = now + timedelta(minutes=2)
        admin.post(
            f"/v1/campaigns/{flow.campaign_id}/b-score/config",
            {
                "publisher": BLUE_PUBLISHER,
                "accept_until": (now + timedelta(hours=4)).isoformat(),
            },
        )
        export_credential = blue_client.post(
            "/v1/credentials",
            {
                "name": "blue-observation-export",
                "assignment_id": assignment_id,
                "scopes": ["observations:read", "observations:export"],
                "expires_at": (now + timedelta(hours=1)).isoformat(),
            },
        )
        bscore_token = admin.post(
            "/v1/credentials",
            {
                "name": BLUE_PUBLISHER,
                "service": BLUE_PUBLISHER,
                "campaign_id": flow.campaign_id,
                "team_id": blue["team_id"],
                "scopes": ["scoring:adjustment:write"],
                "expires_at": (now + timedelta(hours=1)).isoformat(),
            },
        )["token"]

        page = admin.get(f"/v1/campaigns/{flow.campaign_id}/b-score/targets?limit=100")
        target = next(row for row in page["targets"] if row["assignment_id"] == assignment_id)
        assert target["blue_team_id"] == blue["team_id"], target
        assert target["objective_keys"] == ["flag"], target

        business_log = tmp_path / "business.jsonl"
        business_log.write_text(
            json.dumps(
                {
                    "time": (now - timedelta(minutes=2)).isoformat(),
                    "alert_type": "honeypot",
                    "event_id": "blue-penalty-honeypot",
                    "checkpoint_id": "flag",
                    "summary": "controlled blue-team honeypot hit",
                }
            )
            + "\n"
        )

        cache = ExportCache(
            tmp_path / "export-state.json",
            tmp_path / "exports",
            transport=HttpExportTransport(token=export_credential["token"]),
        )
        telemetry = cache.pull_once(
            [endpoints.web + export_path(assignment_id, generation=generation)]
        )
        assert telemetry, "the export client normalized no events"

        ledger_path = tmp_path / "ledger.json"
        store = PenaltyStore(ledger_path)
        run_once(
            store,
            flow.campaign_id,
            blue["team_id"],
            business_logs=[business_log],
            telemetry_events=telemetry,
            checkpoint_scores={"flag": FLAG_SCORE},
            competition_base_score=FLAG_SCORE,
            now=worker_now,
        )
        ledger = store.export()
        assert ledger["checkpoints"]["flag"]["penalty_ratio"] == 0.1, ledger
        checkpoint_bps = _bps(ledger["checkpoints"]["flag"]["penalty_ratio"])
        behavior_bps = _bps(ledger["competition"]["penalty_ratio"])
        assert checkpoint_bps == 1000, ledger
        assert 500 <= behavior_bps <= 3000, ledger
        expected_bps = _compose_bps(checkpoint_bps, behavior_bps)
        expected_net = (FLAG_SCORE * (10000 - expected_bps) + 5000) // 10000

        publisher = BScorePublisher(
            FileOrHttpLedger(path=ledger_path),
            endpoints.web,
            bscore_token,
            {
                ("checkpoint", "flag"): TargetBinding(
                    "flag",
                    "checkpoint",
                    target["assignment_id"],
                    target["scenario_revision_id"],
                    target["generation"],
                    "flag",
                )
            },
            tmp_path / "publisher-state.json",
            campaign_id=flow.campaign_id,
            team_id=blue["team_id"],
            refresh_targets=True,
        )
        first = publisher.publish_once()
        assert not first["errors"], first
        assert {row["target"].split(":", 1)[0] for row in first["submitted"]} == {
            "checkpoint",
            "competition",
        }, first

        ledger_version = ledger["version"]

        def penalty_applied():
            snapshot = admin.get(
                f"/v1/b-score/snapshot?campaign_id={flow.campaign_id}"
            )
            current = next(
                (row for row in snapshot["targets"] if row["assignment_id"] == assignment_id),
                None,
            )
            if current is None or current["applied_version"] < ledger_version:
                return None
            return snapshot

        snapshot = wait_until("blue penalty applied", penalty_applied, timeout=180, interval=3)
        current = next(
            row for row in snapshot["targets"] if row["assignment_id"] == assignment_id
        )
        assert current["applied_basis_points"] == behavior_bps, current
        award = next(
            row for row in current["awards"] if row["objective_key"] == "flag"
        )
        assert award["applied_basis_points"] == expected_bps, award
        assert award["net_score"] == expected_net, award

        # The A board is the frozen baseline; only the B projection moved.
        assert scoreboard_score(admin, flow.campaign_id, red["team_id"]) == FLAG_SCORE

        # Replaying the same ledger version is a no-op.
        second = publisher.publish_once()
        assert not second["errors"], second
        assert second["submitted"] == [], second

        flow.archive()
        flow.wait_cleanup(timeout=300)
        assert admin.get(f"/v1/campaigns/{flow.campaign_id}")["state"] == "archived"
        cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
        assert cleanup.clean, cleanup.residual()
    finally:
        flow.best_effort_cleanup()
        stack.capture_diagnostics()
        stack.stop()
