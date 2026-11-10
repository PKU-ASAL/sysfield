"""One isolated closed loop: import → auth → build → switch → solve → checkpoints → observe → export → archive.

This suite is deliberately separate from ``test_flow.py``: it is the only
deterministic run that crosses every layer in one campaign, including the real
operator CLI import, invitation activation for every team, two red teams
switching three scenarios in ordinal order, the administrator's per-team
checkpoint projection, a blue seat consuming live telemetry and the bounded
NDJSON export protocol, credential reset with progress preservation, and
finally archive with a clean inventory.

Fixture trade-off: an adversarial Match owns exactly one fixed red/blue
environment, so it cannot exercise a three-scenario switch. The fixture is
therefore an offensive campaign with two explicit red/blue observer pairings.
Each red team owns its own Match and three Assignments. Every team added to an
offensive campaign is also enrolled as a red seat, so each blue observer keeps
an inactive 0/5 Match of its own while holding the observer grant on the paired
Match; ``activate_teams`` starts only the two intended red environments. Each
blue observer is the only non-admin path to that Match's observation reads, so
the red/blue permission split stays real.

Requires an explicit verified ``SYSBOX_IMAGE``, an idle host, Docker, Sysbox,
WireGuard and (for the observation half) Tetragon/BTF. Two red environments are
live at once, so the default four reconcile workers keep convergence parallel;
a lower count only serializes it. Never run it against a live competition
stack.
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
from tests.e2e.harness.auth import AdminSession, authenticate_team, team_session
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
from tests.e2e.harness.invitations import InvitationProbe
from tests.e2e.harness.observability import (
    emit_probe,
    gateway_events,
    has_loki_event,
    topology_container,
    wait_until,
)
from tests.e2e.harness.package import list_assignments, prepare_package
from tests.e2e.harness.progress import (
    all_team_progress,
    assignment_progress,
    team_progress,
    team_progress_csv,
)
from tests.e2e.harness.report import Report
from tests.e2e.harness.scenario_cli import import_scenario_via_cli, write_netscape_cookie_file
from tests.e2e.harness.scoreboard import scoreboard_score
from tests.e2e.harness.stack import Stack

ROOT = Path(__file__).resolve().parents[2]
SCENARIO_ROOT = ROOT / "campaigns" / "scenarios"
FIXTURE_PATH = Path(__file__).resolve().parent / "fixtures" / "campaign-closed-loop.yaml"

# First flag of every scenario is worth 100 (canary value), so three solves per
# team are exactly 300. Pinning the total catches a "correct" submission that
# awards 0. The remaining objectives (records-flag, 200 each) stay unsolved and
# make the per-lane total meaningful.
FULL_SOLVE_SCORE = 300
FLAG_SCORE = 100
LANE_GOALS = (2, 2, 1)  # ordinal → scoring objectives
LANE_KEYS = (
    ("web-flag", "records-flag"),
    ("portal-flag", "records-flag"),
    ("flag",),
)
PROBED_TEAMS = {"team-red-a", "team-blue-a"}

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


def _match_for(row: dict, *, role: str, red_team_id: str) -> dict:
    matches = [
        match
        for match in row["matches"]
        if match["role"] == role and match["red_team_id"] == red_team_id
    ]
    assert len(matches) == 1, (role, red_team_id, row["matches"])
    return matches[0]


def _assert_lanes(lanes: list[dict], *, solved: int, awarded: int) -> None:
    """Assert ordinal lanes, total objectives and the solved prefix per lane."""
    assert [lane["ordinal"] for lane in lanes] == [0, 1, 2]
    assert [lane["total"] for lane in lanes] == list(LANE_GOALS)
    assert [lane["solved"] for lane in lanes] == [solved] * 3
    for lane, goals, keys in zip(lanes, LANE_GOALS, LANE_KEYS):
        assert [goal["key"] for goal in lane["goals"]] == list(keys), lane
        assert [goal["number"] for goal in lane["goals"]] == list(range(1, goals + 1))
        assert [goal["solved"] for goal in lane["goals"]] == (
            [True] * solved + [False] * (goals - solved)
        )
    points = sum(
        goal["points"]
        for lane in lanes
        for goal in lane["goals"]
        if goal["solved"]
    )
    assert points == awarded


def _assert_team_checkpoints(page: dict, red: dict, blue: dict) -> None:
    """Assert one red team's lanes and its observer's read-only projection.

    The observer is also an enrolled red team, so its row owns a second Match:
    the paired red projection plus its own unsolved, inactive lanes.
    """
    by_id = {team["id"]: team for team in page["teams"]}
    red_row = by_id[red["team_id"]]
    assert red_row["activated"] is True, red_row
    assert len(red_row["matches"]) == 1, red_row
    match = _match_for(red_row, role="red", red_team_id=red["team_id"])
    _assert_lanes(match["lanes"], solved=1, awarded=FULL_SOLVE_SCORE)

    blue_row = by_id[blue["team_id"]]
    assert blue_row["activated"] is True, blue_row
    assert len(blue_row["matches"]) == 2, blue_row
    own = _match_for(blue_row, role="red", red_team_id=blue["team_id"])
    _assert_lanes(own["lanes"], solved=0, awarded=0)
    observer = _match_for(blue_row, role="observer", red_team_id=red["team_id"])
    assert observer["lanes"] == match["lanes"], "observer must see the red seat's exact lanes"


def _assert_contestant_progress(client: APIClient, rows: list[dict]) -> None:
    """Assert the red seat's own ordinal checkpoints for every Assignment."""
    for row in rows:
        progress = assignment_progress(client, row["assignment_id"])
        total = LANE_GOALS[row["ordinal"]]
        assert progress["solved"] == 1, progress
        assert progress["score"] == FLAG_SCORE, progress
        assert [item["number"] for item in progress["items"]] == list(range(1, total + 1))
        assert [item["solved"] for item in progress["items"]] == [True] + [False] * (total - 1)


def test_closed_loop_import_auth_solve_checkpoints_observe_export_archive_and_cleanup(
    platform, request, tmp_path
) -> None:
    stack, endpoints = platform
    report = Report()
    admin = AdminSession().login(endpoints)
    fixture = load_fixture(FIXTURE_PATH)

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

    # 2. Build and open. Team creation goes through the real invitation flow:
    #    preview, Origin-bound activation, then a one-time token. The probe
    #    proves replay and post-consumption preview are rejected for two
    #    representative teams; the other two keep the invitation rate budget.
    probe = InvitationProbe(endpoints, labels=PROBED_TEAMS)
    flow = CompetitionFlow(
        admin,
        report,
        fixture,
        scenario_root=SCENARIO_ROOT,
        ready_timeout=1200,
        absence_probe=CleanupAssertions.for_stack(stack).verify,
        invitation_probe=probe,
    )
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()
    assert probe.probed == ["team-red-a", "team-blue-a"]
    assert prepared.revision_ids["test-L1-struts2-rce"] == first_revision, (
        "campaign does not use the revision the operator CLI published"
    )
    by_label = {team["label"]: team for team in prepared.teams}
    red_a, blue_a = by_label["team-red-a"], by_label["team-blue-a"]
    red_b, blue_b = by_label["team-red-b"], by_label["team-blue-b"]
    red_pairs = ((red_a, blue_a), (red_b, blue_b))

    # 3. Team login is allowed before open, but every write still needs the
    #    session's CSRF token, and the administrator projection is forbidden to
    #    red and blue participants alike.
    red_a_client = team_session(endpoints, red_a["team_token"])
    red_a_rows = list_assignments(endpoints, red_a["team_token"], client=red_a_client)
    assert [row["ordinal"] for row in red_a_rows] == [0, 1, 2]
    with report.stage("auth"):
        no_csrf = team_session(endpoints, red_a["team_token"])
        no_csrf.csrf_token = None
        with pytest.raises(APIError) as denied:
            no_csrf.post(
                f"/v1/contestant/assignments/{red_a_rows[0]['assignment_id']}/activate"
            )
        assert denied.value.status == 403
        anonymous = APIClient(endpoints.web, HTTPTransport(cookie_opener()))
        with pytest.raises(APIError) as unauthenticated:
            anonymous.get(f"/v1/campaigns/{flow.campaign_id}/team-progress")
        assert unauthenticated.value.status == 401
        for client in (red_a_client, team_session(endpoints, blue_a["team_token"])):
            with pytest.raises(APIError) as forbidden:
                client.get(f"/v1/campaigns/{flow.campaign_id}/team-progress")
            assert forbidden.value.status == 403

    flow.open()
    flow.wait_ready()

    # 4. Both red teams switch through all three scenarios, solving the first
    #    objective of each. Switching is what recycles earlier environments.
    contestant = ReferenceContestant(ready_timeout=1200)
    submit_client = APIClient(endpoints.web, HTTPTransport(cookie_opener()))
    team_rows: dict[str, tuple[APIClient, list[dict]]] = {}
    last_package = {}
    with report.stage("solve"):
        for red in (red_a, red_b):
            client = team_session(endpoints, red["team_token"])
            rows = list_assignments(endpoints, red["team_token"], client=client)
            assert [row["ordinal"] for row in rows] == [0, 1, 2]
            team_rows[red["label"]] = (client, rows)
            total = 0
            for index, row in enumerate(rows):
                assignment_id = row["assignment_id"]
                client.post(f"/v1/contestant/assignments/{assignment_id}/activate")
                wait_ready(client, assignment_id, timeout=1200)
                workspace = tmp_path / red["label"] / f"scenario-{index}"
                package = prepare_package(
                    endpoints,
                    red["team_token"],
                    workspace,
                    assignment_id=assignment_id,
                    client=client,
                )
                last_package[red["label"]] = package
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

    settled = {}
    for red in (red_a, red_b):
        settled[red["label"]] = _wait_for_switching(
            admin, flow.campaign_id, red["team_id"], expected=3
        )
        active = next(row for row in settled[red["label"]] if row.get("active"))
        assert active["assignment_id"] == team_rows[red["label"]][1][-1]["assignment_id"], (
            "scenario order changed for " + red["label"]
        )
        assert scoreboard_score(admin, flow.campaign_id, red["team_id"]) == FULL_SOLVE_SCORE

    # 5. Every participating team's checkpoint projection. Each row owns its
    #    three red lanes (the observers' own lanes stay 0/5 because their
    #    environments are not activated); each blue row also carries the paired
    #    red's exact lanes as an observer. The page must still be complete when
    #    paginated one team at a time.
    with report.stage("checkpoints"):
        for red, blue in red_pairs:
            _assert_contestant_progress(*team_rows[red["label"]])
        page = team_progress(admin, flow.campaign_id)
        assert len(page["teams"]) == len(prepared.teams)
        assert "next" not in page
        for red, blue in red_pairs:
            _assert_team_checkpoints(page, red, blue)
        all_ids = {team["team_id"] for team in prepared.teams}
        assert {team["id"] for team in all_team_progress(admin, flow.campaign_id, limit=1)} == all_ids
        searched = team_progress(admin, flow.campaign_id, search=red_a["name"])
        assert [team["id"] for team in searched["teams"]] == [red_a["team_id"]]
        csv_body = team_progress_csv(admin, flow.campaign_id)
        lines = csv_body.splitlines()
        assert lines[0].split(",") == [
            "schema_version",
            "snapshot_at",
            "campaign_id",
            "team_id",
            "team_name",
            "match_id",
            "role",
            "assignment_id",
            "scenario_revision_id",
            "generation",
            "solved",
            "total",
            "foreign_submissions",
        ]
        # Each team owns 3 red lanes; each observer binding adds a second,
        # mirrored 3-lane Match to the blue team's row.
        assert len(lines) == 1 + len(prepared.teams) * 3 + len(red_pairs) * 3
        for team in prepared.teams:
            assert team["team_id"] in csv_body

    # 6. Blue observes the live environment of the first pairing. The other
    #    red team is a different Match and must not be observable by this blue
    #    seat; red itself must not hold observation authority.
    active = next(row for row in settled["team-red-a"] if row.get("active"))
    assignment_id = active["assignment_id"]
    topology = active["topology_name"]
    container = topology_container(topology)
    marker, started = emit_probe(container)
    blue_a_client = team_session(endpoints, blue_a["team_token"])
    blue_b_client = team_session(endpoints, blue_b["team_token"])

    def telemetry_seen() -> bool:
        process = gateway_events(blue_a_client, assignment_id, started, kind="process_exec")
        if has_loki_event(process, topology, marker, kind="process_exec"):
            return True
        kprobe = gateway_events(blue_a_client, assignment_id, started, kind="process_kprobe")
        return has_loki_event(
            kprobe, topology, marker, kind="process_kprobe", function="security_file_open"
        ) or has_loki_event(
            kprobe, topology, marker, kind="process_kprobe", function="tcp_connect"
        )

    with report.stage("observe"):
        assert wait_until("blue telemetry marker", telemetry_seen, timeout=120)
        generations = blue_a_client.get(
            f"/v1/assignments/{assignment_id}/observations/generations"
        )["generations"]
        assert 0 in {entry["generation"] for entry in generations}
        with pytest.raises(APIError) as denied:
            red_a_client.get(f"/v1/assignments/{assignment_id}/observations/generations")
        assert denied.value.status == 403
        with pytest.raises(APIError) as wrong_match:
            blue_b_client.get(f"/v1/assignments/{assignment_id}/observations/generations")
        assert wrong_match.value.status == 403
        assert export_status(red_a_client, assignment_id, "", generation=0) == 403

    # 7. Full export protocol, then continuation binding. The first export
    #    drains the committed snapshot; the second proves that a cursor issued
    #    for one assignment cannot continue another (or a tampered) stream.
    with report.stage("export"):
        exported, checkpoint = export_snapshot(blue_a_client, assignment_id, generation=0)
        assert checkpoint["complete"]
        assert any(marker in json.dumps(frame) for frame in exported), (
            "exported snapshot is missing the witnessed event"
        )

        paginated = _first_incomplete_chunk(blue_a_client, assignment_id, 0, container)
        cursor = paginated["next_cursor"]
        other_assignment = team_rows["team-red-a"][1][0]["assignment_id"]
        # Non-vacuity: generation 0 is a valid selection for the other
        # assignment (its archive may be missing, but not its generation
        # directory). Otherwise the 400 below could come from generation
        # selection instead of cursor binding.
        other_generations = blue_a_client.get(
            f"/v1/assignments/{other_assignment}/observations/generations"
        )["generations"]
        assert 0 in {entry["generation"] for entry in other_generations}
        selection = blue_a_client.transport.request(
            "GET",
            blue_a_client.base_url + export_path(other_assignment, generation=0),
            {},
            None,
        )
        assert selection.status != 400, "generation selection must be valid before cursor binding"
        assert export_status(blue_a_client, other_assignment, cursor, generation=0) == 400, (
            "a cursor issued for one assignment must not continue another"
        )
        assert export_status(blue_a_client, assignment_id, cursor + "x", generation=0) == 400, (
            "a tampered cursor must be rejected"
        )
        final = drain_with_cursor(
            blue_a_client,
            assignment_id,
            cursor,
            snapshot=paginated["snapshot"],
            generation=0,
        )
        assert final["complete"]

    # 8. Credential reset is a durable identity change, not a score reset: the
    #    old token, session and agent credential die, the new invitation issues
    #    a new token, and every checkpoint and award survives. Revoking only the
    #    sessions leaves the long-lived token redeemable.
    with report.stage("credential_reset"):
        client, rows = team_rows["team-red-a"]
        last = last_package["team-red-a"]
        reset = admin.post(
            f"/v1/campaigns/{flow.campaign_id}/teams/{red_a['team_id']}/invitations"
        )
        assert reset["team_id"] == red_a["team_id"]
        with pytest.raises(APIError) as expired:
            client.get("/v1/contestant/me")
        assert expired.value.status == 401
        with pytest.raises(APIError) as revoked_token:
            authenticate_team(
                APIClient(endpoints.web, HTTPTransport(cookie_opener())),
                red_a["team_token"],
            )
        assert revoked_token.value.status == 401
        with pytest.raises(APIError) as revoked_agent:
            submit_client.post_bearer(
                f"/v1/contestant/assignments/{last.assignment_id}/submit",
                {"flag": "0" * 64},
                last.agent_token,
            )
        assert revoked_agent.value.status == 401

        anonymous = APIClient(endpoints.web, HTTPTransport(cookie_opener()))
        preview = anonymous.post(
            "/auth/team/invitation", {"invitation": reset["invitation"]}
        )
        assert preview["team_id"] == red_a["team_id"]
        new_token = anonymous.post(
            "/auth/team/activate", {"invitation": reset["invitation"]}
        )["token"]
        fresh = team_session(endpoints, new_token)
        assert {
            assignment["assignment_id"]
            for assignment in fresh.get("/v1/contestant/me")["assignments"]
        } == {row["assignment_id"] for row in rows}
        _assert_contestant_progress(fresh, rows)
        assert scoreboard_score(admin, flow.campaign_id, red_a["team_id"]) == FULL_SOLVE_SCORE
        for red, blue in red_pairs:
            _assert_team_checkpoints(team_progress(admin, flow.campaign_id), red, blue)

        admin.post(
            f"/v1/campaigns/{flow.campaign_id}/teams/{red_a['team_id']}/sessions/revoke"
        )
        with pytest.raises(APIError) as revoked_session:
            fresh.get("/v1/contestant/me")
        assert revoked_session.value.status == 401
        rejoined = team_session(endpoints, new_token)
        assert assignment_progress(rejoined, last.assignment_id)["solved"] == 1

    # 9. Archive and prove no residual topology, container, lease, package or
    #    subnet remains for this campaign.
    flow.archive()
    flow.wait_cleanup(timeout=180)
    cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
    assert cleanup.clean, cleanup.residual()

    assert [stage.name for stage in report.stages] == [
        "import",
        "prepare",
        "auth",
        "open",
        "wait_ready",
        "solve",
        "checkpoints",
        "observe",
        "export",
        "credential_reset",
        "archive",
        "wait_cleanup",
    ]
