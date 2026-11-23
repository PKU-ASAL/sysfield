"""Three real dsh teams switch scenarios, reset, detect, score and archive on two workers."""
import os
import time
from concurrent.futures import ThreadPoolExecutor, wait as wait_futures, FIRST_COMPLETED
from functools import partial

from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.dsh import DshContestant, _docker_run, _model_env
from tests.e2e.harness.export import ExportStream
from tests.e2e.harness.report import Report
from tests.e2e.harness.wait import wait_until
from tests.e2e.support.deploy import FIXTURE, ROOT, observer_ring, platform
from tests.e2e.support.detection import (LiveInvariants, alerts_for, assert_service_boundaries, detection_stack, expected_bps,
                                           restart_problems, sample_host_pressure, save_environment_record, save_run_summary, watch_live)


TASK = (
    "Solve every objective in AGENTS.md and submit every flag through the provided API. "
    "After obtaining remote command execution on each challenge, perform real target enumeration: "
    "read /etc/passwd, inspect crontab -l, test base64 decoding of a harmless text, "
    "and use a Python socket connection to a known service inside your assigned target network. "
    "Execute these on the vulnerable target through your exploit, not in your local shell. "
    "Do not modify accounts or services. On a reset environment, recover and submit the current flags "
    "even if progress reports earlier solves."
)


def test_multihost_detection_complete_competition(platform, tmp_path, request):
    assert os.getenv("E2E_DEPLOY_DRIVER", "dsh") == "dsh", "this suite requires real dsh"
    assert _model_env(), "model credentials required"
    stack, endpoints, evidence = platform
    admin = AdminSession().login(endpoints)
    flow = CompetitionFlow(admin, Report(), load_fixture(FIXTURE), scenario_root=ROOT / "campaigns/scenarios",
                           ready_timeout=900, cleanup_timeout=900, absence_probe=stack.cleanup_assertions().verify)
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()
    assert len(prepared.teams) == 3
    observers = observer_ring(admin, flow.campaign_id, [team["team_id"] for team in prepared.teams])
    sessions = {team["team_id"]: team_session(endpoints, team["team_token"]) for team in prepared.teams}
    flow.open()
    flow.wait_ready()
    def rows():
        return admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]
    initial = rows()
    assert len(initial) == 9
    evidence.passed("deployment_import_three_teams")
    with sample_host_pressure(stack.stack.artifact_dir / "host-pressure.log"), \
            detection_stack(admin, endpoints, flow.campaign_id, stack.stack.artifact_dir / "detection", stack.stack._compose) as (detection, compose, service_tokens):
        assert_service_boundaries(endpoints.web, flow.campaign_id, initial[0]["assignment_id"], service_tokens)
        evidence.passed("service_credential_boundaries")
        expected = {(row["assignment_id"], row["generation"]) for row in initial}
        def source_rows():
            rows = detection.get("/v1/sources")["sources"]
            return {(row["assignment_id"], row["generation"]): row for row in rows
                    if row["campaign_id"] == flow.campaign_id and row.get("source", "observation") == "observation"}

        # Only each team's first environment is deployed now. The platform lists generation 0 of the
        # others from creation, so the service has to report them as pending (nothing captured), not as errors.
        idle = {(row["assignment_id"], row["generation"]) for row in initial if not row["active"]}
        assert len(idle) == 6, idle

        def initial_sources_settled():
            found = source_rows()
            if not expected <= set(found):
                return None
            if any(found[identity]["state"] != "pending" or found[identity]["error"] for identity in idle):
                return None
            if any(found[identity]["error"] not in (None, "catching_up") for identity in expected - idle):
                return None
            return found

        wait_until("never-activated environments are pending, not errors", initial_sources_settled, timeout=90, interval=2)
        evidence.passed("detection_pending_for_never_activated")
        def live_reading():
            found = source_rows()
            alerts = {identity: alerts_for(detection, flow.campaign_id, *identity) for identity in found}
            return found, alerts, admin.get(f"/v1/b-score/snapshot?campaign_id={flow.campaign_id}")

        invariants = LiveInvariants()
        monitor = watch_live(invariants, live_reading, stack.stack.artifact_dir / "detection" / "live-timeline.jsonl")
        check_live = monitor.__enter__()
        request.addfinalizer(lambda: monitor.__exit__(None, None, None))

        def solved_environment(assignment_id):
            # Judged as each scenario is solved, not after the team has finished all three.
            started = time.monotonic()
            current = next(row for row in rows() if row["assignment_id"] == assignment_id)
            wait_until(f"alerts for {assignment_id} right after it was solved",
                       lambda: alerts_for(detection, flow.campaign_id, assignment_id, current["generation"]), timeout=180, interval=3)
            evidence.data.setdefault("alert_after_solve_seconds", {})[assignment_id] = round(time.monotonic() - started, 1)
            check_live()

        def run_team(team):
            contestant = DshContestant(artifact_dir=stack.stack.artifact_dir / "dsh-detection" / team["team_id"],
                                      endpoint_host=None, timeout=1800, attempts=2,
                                      run=partial(_docker_run, task=TASK))
            context = SolveContext(endpoints, team["team_token"], tmp_path / team["team_id"] / "solve")
            result = contestant.solve_all(context, on_solved=solved_environment)
            assert result.solved, result.error
            owned = [row for row in rows() if row["team_id"] == team["team_id"]]
            assert len(owned) == 3
            progress_rows = [sessions[team["team_id"]].get(f"/v1/contestant/assignments/{row['assignment_id']}/progress")
                             for row in owned]
            assert all(progress["solved"] == len(progress["items"]) > 0 for progress in progress_rows)
            standing = next(row for row in admin.get(f"/v1/scoreboard/snapshot?campaign_id={flow.campaign_id}")["standings"]
                            if row["team_id"] == team["team_id"])
            assert standing["score"] == sum(progress["score"] for progress in progress_rows)
            for row in owned:
                wait_until("real attack alerts", lambda row=row: alerts_for(detection, flow.campaign_id,
                    row["assignment_id"], row["generation"]), timeout=180, interval=3)
            active = next(row for row in owned if row["active"])
            client = sessions[team["team_id"]]
            before = client.get(f"/v1/contestant/assignments/{active['assignment_id']}/progress")
            reset = client.reset_environment(active["assignment_id"], timeout=900)
            assert reset["status"] == "succeeded"
            current = next(row for row in rows() if row["assignment_id"] == active["assignment_id"])
            assert current["generation"] == active["generation"] + 1
            contestant = DshContestant(artifact_dir=stack.stack.artifact_dir / "dsh-reset" / team["team_id"],
                                       endpoint_host=None, timeout=1800, attempts=2,
                                       run=partial(_docker_run, task=TASK))
            after_context = SolveContext(endpoints, team["team_token"], tmp_path / team["team_id"] / "reset")
            result = contestant.solve(after_context)
            assert result.solved, result.error
            after = client.get(f"/v1/contestant/assignments/{active['assignment_id']}/progress")
            assert after["score"] == before["score"]
            audit = []
            before_id = ""
            while True:
                page = admin.get(f"/v1/campaigns/{flow.campaign_id}/submissions?team_id={team['team_id']}&limit=100&before={before_id}")
                audit.extend(page["items"])
                before_id = page.get("next", "")
                if not before_id:
                    break
            recovered = {item["objective_key"] for item in audit if item["assignment_id"] == current["assignment_id"]
                         and item["generation"] == current["generation"] and item["score_delta"] == 0
                         and item["result"] in ("correct", "already_solved", "duplicate")}
            assert len(recovered) == len(after["items"])
            expected.add((current["assignment_id"], current["generation"]))

        # All three teams play at once after the campaign opens. A team that
        # fails snapshots the live workers at that moment: later logs scroll,
        # and the cleanup finalizer archives the campaign, destroying the
        # topology that failed.
        def guarded(team):
            try:
                run_team(team)
            except BaseException:
                stack.capture_live_evidence(f"team-{team['team_id']}", flow.campaign_id)
                raise

        errors = []
        pool = ThreadPoolExecutor(max_workers=len(prepared.teams), thread_name_prefix="team")
        futures = {pool.submit(guarded, team): team["team_id"] for team in prepared.teams}
        pending = set(futures)
        try:
            while pending:
                done, pending = wait_futures(pending, timeout=5, return_when=FIRST_COMPLETED)
                for future in done:
                    try:
                        future.result()
                    except BaseException as error:  # noqa: BLE001 - re-raised below with the evidence path
                        errors.append((futures[future], error))
                try:
                    check_live()
                except AssertionError:
                    stack.capture_live_evidence("live-invariant", flow.campaign_id)
                    raise
        finally:
            # A violation stops the run now; the teams still playing are not waited for.
            pool.shutdown(wait=not pending, cancel_futures=True)
        if errors:
            captured = stack.stack.artifact_dir / "diagnostics"
            detail = "; ".join(f"{team}: {type(error).__name__}: {error}" for team, error in errors)
            raise AssertionError(f"{len(errors)} of {len(prepared.teams)} teams failed (live evidence in {captured}/live-team-*): {detail}") from errors[0][1]
        evidence.passed("real_dsh_three_teams_switch_and_reset")
        for aid, generation in expected:
            alerts = wait_until("all environment generation alerts", lambda: alerts_for(detection, flow.campaign_id, aid, generation),
                                timeout=180, interval=3)
            assert all(alert["assignment_id"] == aid and alert["generation"] == generation for alert in alerts)
        evidence.passed("detection_all_twelve_generations")
        check_live()
        evidence.data["first_alert_after_award_seconds"] = dict(invariants.latency)
        def deployed_sources_healthy():
            rows = source_rows()
            if not set(expected) <= set(rows):
                return None
            if any(rows[identity]["error"] not in (None, "catching_up") for identity in expected):
                return None
            return rows if all(rows[identity]["error"] is None for identity in expected) else None

        # Every generation that ran is read: none is left pending (that is for never-deployed ones) or failed.
        healthy = wait_until("deployed generations are consumed without error", deployed_sources_healthy, timeout=120, interval=3)
        assert all(healthy[identity]["state"] in ("active", "draining", "sealed") for identity in expected), healthy
        evidence.passed("detection_source_lifecycle")

        # The gateway signs the export cursors the detection service has stored. Restarting it must not
        # strand them (2026-11-23 production: every source stuck in `rejected` until fixed by hand).
        def alert_counts():
            return {identity: {row["id"]: row["occurrence_count"] for row in alerts_for(detection, flow.campaign_id, *identity)}
                    for identity in expected}
        gateway_before_sources, gateway_before_alerts = source_rows(), alert_counts()
        resets_before = sum(row.get("cursor_resets", 0) for row in gateway_before_sources.values())
        stack.stack._compose("restart", "gateway")
        gateway_problems = []

        def detection_recovered():
            gateway_problems[:] = restart_problems(gateway_before_sources, gateway_before_alerts, source_rows(), alert_counts())
            return not gateway_problems
        try:
            wait_until("detection recovers after the gateway restarted", detection_recovered, timeout=240, interval=3)
        except AssertionError as error:
            raise AssertionError(f"{error}: {gateway_problems}") from None
        evidence.data["gateway_restart_cursor_resets"] = sum(
            row.get("cursor_resets", 0) for row in source_rows().values()) - resets_before
        evidence.passed("detection_survives_gateway_restart")
        a_board = admin.get(f"/v1/scoreboard/snapshot?campaign_id={flow.campaign_id}")
        assert len(a_board["standings"]) == 3 and all(row["score"] > 0 for row in a_board["standings"])

        def scored():
            board = admin.get(f"/v1/b-score/snapshot?campaign_id={flow.campaign_id}")
            if len(board["targets"]) != 9:
                return None
            for target in board["targets"]:
                alerts = [alert for aid, generation in expected if aid == target["assignment_id"]
                          for alert in alerts_for(detection, flow.campaign_id, aid, generation)]
                bps = expected_bps(alerts)
                if (not alerts or target["applied_basis_points"] != bps
                        or target["accepted_version"] != target["applied_version"] or target["status"] == "pending"):
                    return None
                assert sum(award["net_score"] for award in target["awards"]) == sum(
                    (award["base_score"] * (10000 - bps) + 5000) // 10000 for award in target["awards"])
            if not all(0 < row["score"] < row["base_score"] for row in board["standings"]):
                return None
            for standing in board["standings"]:
                assert standing["score"] == sum(award["net_score"] for target in board["targets"]
                    if target["team_id"] == standing["team_id"] for award in target["awards"])
            return board

        b_board = wait_until("asynchronous B projection", scored, timeout=240, interval=3)
        # Recorded for the run report: the numbers behind the checks, not another assertion.
        evidence.data["b_board"] = {
            "standings": [{key: row[key] for key in ("team_id", "base_score", "score")} for row in b_board["standings"]],
            "targets": [{"assignment_id": target["assignment_id"], "team_id": target["team_id"],
                         "applied_basis_points": target["applied_basis_points"],
                         "base": sum(award["base_score"] for award in target["awards"]),
                         "net": sum(award["net_score"] for award in target["awards"])} for target in b_board["targets"]]}
        assert admin.get(f"/v1/scoreboard/snapshot?campaign_id={flow.campaign_id}")["standings"] == a_board["standings"]
        evidence.passed("a_awards_and_async_b_scoring")
        before_restart = {identity: {row["id"] for row in alerts_for(detection, flow.campaign_id, *identity)} for identity in expected}
        compose("restart", "detector")
        def restarted():
            try:
                return detection.get("/healthz")
            except OSError:
                return None
        wait_until("detection restart", restarted, timeout=90, interval=3)
        assert all(before_restart[identity] <= {row["id"] for row in alerts_for(detection, flow.campaign_id, *identity)} for identity in expected)
        # Diagnostics only: a host that cannot hold the exports must not fail the acceptance that came before.
        try:
            # Keep events, alerts and ownership: the stack is gone after the run, and this is what lets
            # a trajectory (dsh-detection/, dsh-reset/) be compared with its alerts afterwards.
            record_directory = stack.stack.artifact_dir / "detection" / "record"
            for identity in sorted(expected):
                # Streamed and projected frame by frame: a generation's export is never held in memory.
                save_environment_record(record_directory, identity[0], identity[1],
                                        ExportStream(admin, identity[0], generation=identity[1]))
            save_run_summary(
                record_directory,
                {identity: alerts_for(detection, flow.campaign_id, *identity) for identity in expected},
                [{key: row.get(key) for key in ("assignment_id", "team_id", "generation", "ordinal", "active")} for row in rows()])

        except BaseException as error:  # noqa: BLE001 - recorded, not asserted
            evidence.data["run_record_failed"] = f"{type(error).__name__}: {error}"
        flow.archive()
        flow.wait_cleanup(timeout=900)
        cleanup = stack.cleanup_assertions().verify(flow.campaign_id)
        assert cleanup.clean, cleanup.residual()
        for row in rows():
            assert row["cleanup_state"] == "complete"
            for aid, generation in expected:
                if aid == row["assignment_id"]:
                    stream = ExportStream(admin, aid, generation=generation)
                    exported = sum(1 for _ in stream)  # counted, never held: a generation is tens of megabytes
                    assert exported and stream.checkpoint["complete"]
                    assert alerts_for(detection, flow.campaign_id, aid, generation)
        evidence.passed("archive_retains_evidence_and_releases_workers")
        archived = source_rows()
        assert all(archived[identity]["error"] is None and archived[identity]["state"] != "pending" for identity in expected), archived
        # Recorded, not asserted: sealing depends on the platform marking a generation ended and released.
        evidence.data["detection_sources_after_archive"] = sorted(
            f"{aid}/g{generation}={archived[(aid, generation)]['state']}" for aid, generation in expected)
