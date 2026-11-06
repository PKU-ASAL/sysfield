"""One isolated closed loop: import → build → switch → solve → observe → export → archive.

This suite is deliberately separate from ``test_flow.py``: it is the only
deterministic run that crosses every layer in one campaign, including the real
operator CLI import, a red team switching three scenarios in ordinal order, a
blue seat consuming live telemetry and the bounded NDJSON export protocol, and
finally archive with a clean inventory.

Fixture trade-off: an adversarial Match owns exactly one fixed red/blue
environment, so it cannot exercise a three-scenario switch. ``campaign-closed-loop``
is therefore an offensive ``shared_match`` with a blue observer seat. That is
also the only non-admin path to observation reads, so the red/blue permission
split stays real.

Requires an explicit verified ``SYSBOX_IMAGE``, an idle host, Docker, Sysbox,
WireGuard and (for the observation half) Tetragon/BTF. Never run it against a
live competition stack.
"""

from __future__ import annotations

import json
import os
import subprocess
import time
from pathlib import Path

import pytest

from tests.e2e.harness.api import APIClient, APIError, HTTPTransport, cookie_opener
from tests.e2e.harness.assignments import wait_ready
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.contestants.reference import ConnectedAccess, ReferenceContestant
from tests.e2e.harness.export import (
    drain_with_cursor,
    export_path,
    export_snapshot,
    export_status,
    read_chunk,
)
from tests.e2e.harness.observability import (
    emit_probe,
    gateway_events,
    has_loki_event,
    topology_container,
    wait_until,
)
from tests.e2e.harness.package import list_assignments, prepare_package
from tests.e2e.harness.report import Report
from tests.e2e.harness.scenario_cli import import_scenario_via_cli, write_netscape_cookie_file
from tests.e2e.harness.scoreboard import scoreboard_score
from tests.e2e.harness.stack import Stack

ROOT = Path(__file__).resolve().parents[2]
SCENARIO_ROOT = ROOT / "campaigns" / "scenarios"
FIXTURE_PATH = Path(__file__).resolve().parent / "fixtures" / "campaign-closed-loop.yaml"

# First flag of every scenario is worth 100 (canary value), so three solves are
# exactly 300. Pinning the total catches a "correct" submission that awards 0.
FULL_SOLVE_SCORE = 300
FLAG_SCORE = 100

pytestmark = pytest.mark.skipif(
    not os.environ.get("SYSBOX_IMAGE"),
    reason="requires explicit verified SYSBOX_IMAGE",
)


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    artifact = tmp_path_factory.mktemp("e2e-closed-loop")
    stack = Stack.create(artifact, profiles=("access", "observe"))
    try:
        endpoints = stack.start()
        yield stack, endpoints
    finally:
        stack.capture_diagnostics()
        stack.stop()


def _emit_process_burst(container: str, count: int) -> None:
    """Generate more than one export page's worth of real process events.

    The export budget is 4096 records per chunk; without enough committed
    records the endpoint always answers ``complete`` and no continuation cursor
    ever exists. The burst stays inside the test's own topology container, so it
    is attributed to this assignment and nowhere else.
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


def _first_incomplete_chunk(
    client: APIClient, assignment_id: str, generation: int, container: str
):
    """Wait for a committed archive large enough to require a continuation cursor."""
    for attempt in range(8):
        _emit_process_burst(container, 6000 if attempt == 0 else 4000)
        chunk = read_chunk(
            client, assignment_id, generation=generation, missing_ok=True
        )
        if chunk is not None:
            _, checkpoint = chunk
            if not checkpoint["complete"]:
                assert checkpoint.get("next_cursor"), "incomplete export must issue a cursor"
                return checkpoint
        time.sleep(10)
    raise AssertionError(
        "export never exceeded one chunk; the continuation assertions would be vacuous"
    )


def _wait_for_switching(
    admin: APIClient, campaign_id: str, team_id: str, *, expected: int, timeout: float = 300.0
) -> list[dict]:
    """Wait until exactly one assignment is active and the rest are released."""
    deadline = time.monotonic() + timeout
    while True:
        rows = [
            row
            for row in admin.get(f"/v1/campaigns/{campaign_id}/assignments")["assignments"]
            if row.get("team_id") == team_id
        ]
        if (
            len(rows) == expected
            and sum(bool(row.get("active")) for row in rows) == 1
            and sum(row.get("phase") == "gone" for row in rows) == expected - 1
        ):
            return rows
        if time.monotonic() >= deadline:
            summary = [
                {key: row.get(key) for key in ("assignment_id", "phase", "active")}
                for row in rows
            ]
            raise AssertionError(
                f"{team_id} did not settle on one active and {expected - 1} released "
                f"assignments: {json.dumps(summary)}"
            )
        time.sleep(1.0)


def test_closed_loop_import_solve_observe_export_archive_and_cleanup(
    platform, request, tmp_path
) -> None:
    stack, endpoints = platform
    report = Report()
    admin = AdminSession().login(endpoints)

    # 1. Real operator CLI import. The admin session is persisted as a cookie
    #    file, never as a token; two identical imports must be idempotent.
    with report.stage("import"):
        session_dir = tmp_path / "cli-session"
        session_dir.mkdir(mode=0o700)
        cookie_file = write_netscape_cookie_file(
            admin.transport.cookie_jar(), session_dir / "cookies.txt"
        )
        # The CLI's cookie path derives both Origin and CSRF from --api-url.
        # The platform's CSRF origin is the public web URL (SYSFIELD_AUTH_ORIGIN),
        # so the operator entry point targets the web origin, which proxies /v1.
        api_url = endpoints.web
        l1_bundle = SCENARIO_ROOT / "test-L1-struts2-rce"
        first_revision = import_scenario_via_cli(api_url, l1_bundle, cookie_file)
        second_revision = import_scenario_via_cli(api_url, l1_bundle, cookie_file)
        assert first_revision == second_revision, (
            "re-importing an identical bundle must return the same revision"
        )
        cookie_file.unlink()

    # 2. Build and open. The flow publishes the other two bundles itself; the
    #    campaign must resolve the L1 scenario to the CLI-imported revision.
    flow = CompetitionFlow(
        admin,
        report,
        load_fixture(FIXTURE_PATH),
        scenario_root=SCENARIO_ROOT,
        ready_timeout=1200,
        absence_probe=CleanupAssertions.for_stack(stack).verify,
    )
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()
    assert prepared.revision_ids["test-L1-struts2-rce"] == first_revision, (
        "campaign does not use the revision the operator CLI published"
    )
    flow.open()
    flow.wait_ready()

    red_team = prepared.teams[0]
    blue_team = prepared.teams[1]
    red = team_session(endpoints, red_team["team_token"])
    blue = team_session(endpoints, blue_team["team_token"])
    rows = list_assignments(endpoints, red_team["team_token"], client=red)
    assert [row["ordinal"] for row in rows] == [0, 1, 2]

    # 3. Red team switches through all three scenarios, solving the first
    #    objective of each. Switching is what recycles earlier environments.
    contestant = ReferenceContestant(ready_timeout=1200)
    submit_client = APIClient(endpoints.web, HTTPTransport(cookie_opener()))
    total = 0
    with report.stage("solve"):
        for index, row in enumerate(rows):
            assignment_id = row["assignment_id"]
            red.post(f"/v1/contestant/assignments/{assignment_id}/activate")
            wait_ready(red, assignment_id, timeout=1200)
            workspace = tmp_path / f"red-scenario-{index}"
            package = prepare_package(
                endpoints,
                red_team["team_token"],
                workspace,
                assignment_id=assignment_id,
                client=red,
            )
            access = ConnectedAccess(
                assignment_id=assignment_id,
                display_name=row.get("display_name", ""),
                wg_conf=package.wg_conf,
                agent_token=package.agent_token,
            )
            flag = contestant.read_flag(access)
            submitted = submit_client.post_bearer(
                f"/v1/contestant/assignments/{assignment_id}/submit",
                {"flag": flag},
                package.agent_token,
            )
            assert submitted["status"] == "correct", submitted
            assert submitted["score_delta"] == FLAG_SCORE, submitted
            total += submitted["score_delta"]
        assert total == FULL_SOLVE_SCORE

    rows_after = _wait_for_switching(
        admin, flow.campaign_id, red_team["team_id"], expected=len(rows)
    )
    active = next(row for row in rows_after if row.get("active"))
    assert active["assignment_id"] == rows[-1]["assignment_id"], "scenario order changed"
    assert scoreboard_score(admin, flow.campaign_id, red_team["team_id"]) == FULL_SOLVE_SCORE

    # 4. Blue observes the live environment. Red is a different team and must
    #    not hold observation authority even though it owns the environment.
    assignment_id = active["assignment_id"]
    topology = active["topology_name"]
    container = topology_container(topology)
    marker, started = emit_probe(container)

    def telemetry_seen() -> bool:
        process = gateway_events(blue, assignment_id, started, kind="process_exec")
        if has_loki_event(process, topology, marker, kind="process_exec"):
            return True
        kprobe = gateway_events(blue, assignment_id, started, kind="process_kprobe")
        return has_loki_event(
            kprobe, topology, marker, kind="process_kprobe", function="security_file_open"
        ) or has_loki_event(
            kprobe, topology, marker, kind="process_kprobe", function="tcp_connect"
        )

    with report.stage("observe"):
        assert wait_until("blue telemetry marker", telemetry_seen, timeout=120)
        generations = blue.get(
            f"/v1/assignments/{assignment_id}/observations/generations"
        )["generations"]
        assert 0 in {entry["generation"] for entry in generations}
        with pytest.raises(APIError) as denied:
            red.get(f"/v1/assignments/{assignment_id}/observations/generations")
        assert denied.value.status == 403
        assert export_status(red, assignment_id, "", generation=0) == 403

    # 5. Full export protocol, then continuation binding. The first export
    #    drains the committed snapshot; the second proves that a cursor issued
    #    for one assignment cannot continue another (or a tampered) stream.
    with report.stage("export"):
        exported, checkpoint = export_snapshot(blue, assignment_id, generation=0)
        assert checkpoint["complete"]
        assert any(marker in json.dumps(frame) for frame in exported), (
            "exported snapshot is missing the witnessed event"
        )

        paginated = _first_incomplete_chunk(blue, assignment_id, 0, container)
        cursor = paginated["next_cursor"]
        other_assignment = rows[0]["assignment_id"]
        # Non-vacuity: generation 0 is a valid selection for the other
        # assignment (its archive may be missing, but not its generation
        # directory). Otherwise the 400 below could come from generation
        # selection instead of cursor binding.
        other_generations = blue.get(
            f"/v1/assignments/{other_assignment}/observations/generations"
        )["generations"]
        assert 0 in {entry["generation"] for entry in other_generations}
        probe = blue.transport.request(
            "GET",
            blue.base_url + export_path(other_assignment, generation=0),
            {},
            None,
        )
        assert probe.status != 400, "generation selection must be valid before cursor binding"
        assert export_status(blue, other_assignment, cursor, generation=0) == 400, (
            "a cursor issued for one assignment must not continue another"
        )
        assert export_status(blue, assignment_id, cursor + "x", generation=0) == 400, (
            "a tampered cursor must be rejected"
        )
        final = drain_with_cursor(
            blue,
            assignment_id,
            cursor,
            snapshot=paginated["snapshot"],
            generation=0,
        )
        assert final["complete"]

    # 6. Archive and prove no residual topology, container, lease, package or
    #    subnet remains for this campaign.
    flow.archive()
    flow.wait_cleanup()
    cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
    assert cleanup.clean, cleanup.residual()

    assert [stage.name for stage in report.stages] == [
        "import",
        "prepare",
        "open",
        "wait_ready",
        "solve",
        "observe",
        "export",
        "archive",
        "wait_cleanup",
    ]
