"""Three teams play a full competition while the fleet grows from two workers to three.

The stack is set up with the simplified operator commands (`worker init`, `worker up`, `worker import`,
`worker add`, `detector up/publish`). Two workers hold one live environment each, so three teams cannot all be
placed; the team that waits is placed on the worker that joins later, without restarting anything. The boards and
the detector are read all the time, and every call goes through the production audit configuration of nginx.
The dynamic flows (fleet, shortage, scale-out, SLA, detection, restart, reset, release, retire, audit) are shared with
the fast suite through tests/e2e/support/dynamic_flows.py; what is specific here is the real dsh solving.
Design: tests/e2e/elastic.md.
"""
import os
from concurrent.futures import ThreadPoolExecutor, wait as wait_futures, FIRST_COMPLETED
from functools import partial

from tests.e2e.harness.auth import AdminSession
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.dsh import DshContestant, _docker_run, _model_env
from tests.e2e.harness.wait import wait_until
from tests.e2e.support import dynamic_flows as flows
from tests.e2e.support.detection import alerts_for, detection_stack, sample_host_pressure
from tests.e2e.support.elastic import Stages, elastic_platform  # noqa: F401  (fixture)

TASK = (
    "Solve every objective in AGENTS.md and submit every flag through the provided API. "
    "After obtaining remote command execution on each challenge, perform real target enumeration: "
    "read /etc/passwd, inspect crontab -l, test base64 decoding of a harmless text, "
    "and use a Python socket connection to a known service inside your assigned target network. "
    "Execute these on the vulnerable target through your exploit, not in your local shell. "
    "Do not modify accounts or services. On a reset environment, recover and submit the current flags "
    "even if progress reports earlier solves."
)


def test_elastic_competition(elastic_platform, tmp_path, request):
    assert os.getenv("E2E_DEPLOY_DRIVER", "dsh") == "dsh", "this suite requires real dsh"
    assert _model_env(), "model credentials required"
    stack, endpoints, evidence = elastic_platform
    stage = Stages(stack.log, evidence, on_failure=stack.capture_prometheus)
    artifacts = stack.stack.artifact_dir
    admin = AdminSession().login(endpoints)
    run = flows.DynamicRun(stack=stack, endpoints=endpoints, evidence=evidence, stage=stage, admin=admin,
                           admin_id=admin.get("/auth/session")["user"]["id"], request=request)

    flows.join_fleet(run)
    flows.audit_entrance(run)
    flows.open_campaign(run, request)
    flow, prepared, sessions = run.flow, run.prepared, run.sessions
    rows = run.rows
    starved = flows.shortage(run)

    pressure = sample_host_pressure(artifacts / "host-pressure.log")
    pressure.__enter__()
    request.addfinalizer(lambda: pressure.__exit__(None, None, None))
    with detection_stack(admin, endpoints, flow.campaign_id, artifacts / "detection", stack.stack._compose,
                         defer_publish=True) as (detection, compose, service_tokens):
        run.attach_detection(detection, compose, service_tokens)
        flows.service_boundaries(run, starved["assignment_id"])
        flows.start_timeline(run, "elastic-timeline.jsonl")
        flows.scale_out(run, starved)
        flows.sla_probes(run)
        flows.publish_with_pending(run)
        expected = run.expected
        flows.start_live_monitor(run)
        check_live = run.check_live

        # ── 5. three teams play on three workers ─────────
        def solved_environment(assignment_id):
            current = next(row for row in rows() if row["assignment_id"] == assignment_id)
            wait_until(f"alerts for {assignment_id} right after it was solved",
                       lambda: alerts_for(detection, flow.campaign_id, assignment_id, current["generation"]), timeout=300, interval=3)
            check_live()

        def run_team(team):
            contestant = DshContestant(artifact_dir=artifacts / "dsh-elastic" / team["team_id"], endpoint_host=None, timeout=1800,
                                       attempts=2, run=partial(_docker_run, task=TASK))
            context = SolveContext(endpoints, team["team_token"], tmp_path / team["team_id"] / "solve")
            result = contestant.solve_all(context, on_solved=solved_environment)
            assert result.solved, result.error
            owned = [row for row in rows() if row["team_id"] == team["team_id"]]
            assert len(owned) == 3
            progress_rows = [sessions[team["team_id"]].get(f"/v1/contestant/assignments/{row['assignment_id']}/progress") for row in owned]
            assert all(progress["solved"] == len(progress["items"]) > 0 for progress in progress_rows)
            standing = next(row for row in admin.get(f"/v1/scoreboard/snapshot?campaign_id={flow.campaign_id}")["standings"]
                            if row["team_id"] == team["team_id"])
            assert standing["score"] == sum(progress["score"] for progress in progress_rows)
            for row in owned:
                wait_until("real attack alerts", lambda row=row: alerts_for(detection, flow.campaign_id, row["assignment_id"], row["generation"]),
                           timeout=300, interval=3)
            # The team resets its active environment itself, on a fleet that has just changed shape, and solves it
            # again: a new generation, the old flag rejected, the score kept, every re-submission an audited
            # zero-score submission.
            active = next(row for row in owned if row["active"])
            client = sessions[team["team_id"]]
            before = client.get(f"/v1/contestant/assignments/{active['assignment_id']}/progress")
            reset = client.reset_environment(active["assignment_id"], timeout=900)
            assert reset["status"] == "succeeded", reset
            current = next(row for row in rows() if row["assignment_id"] == active["assignment_id"])
            assert current["generation"] == active["generation"] + 1
            again = DshContestant(artifact_dir=artifacts / "dsh-reset" / team["team_id"], endpoint_host=None, timeout=1800, attempts=2,
                                  run=partial(_docker_run, task=TASK))
            result = again.solve(SolveContext(endpoints, team["team_token"], tmp_path / team["team_id"] / "reset"))
            assert result.solved, result.error
            after = client.get(f"/v1/contestant/assignments/{active['assignment_id']}/progress")
            assert after["score"] == before["score"], "a solved objective is awarded once, across generations"
            audit, before_id = [], ""
            while True:
                page = admin.get(f"/v1/campaigns/{flow.campaign_id}/submissions?team_id={team['team_id']}&limit=100&before={before_id}")
                audit.extend(page["items"])
                before_id = page.get("next", "")
                if not before_id:
                    break
            recovered = {item["objective_key"] for item in audit if item["assignment_id"] == current["assignment_id"]
                         and item["generation"] == current["generation"] and item["score_delta"] == 0
                         and item["result"] in ("correct", "already_solved", "duplicate")}
            assert len(recovered) == len(after["items"]), (recovered, after["items"])
            expected.add((current["assignment_id"], current["generation"]))

        def guarded(team):
            try:
                run_team(team)
            except BaseException:
                stack.capture_live_evidence(f"team-{team['team_id']}", flow.campaign_id)
                raise

        with stage("three teams solve on three workers"):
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
                pool.shutdown(wait=not pending, cancel_futures=True)
            if errors:
                detail = "; ".join(f"{team}: {type(error).__name__}: {error}" for team, error in errors)
                raise AssertionError(f"{len(errors)} of {len(prepared.teams)} teams failed: {detail}") from errors[0][1]
            evidence.passed("real_dsh_three_teams_solve_on_three_workers")

        flows.detection_and_boards(run)
        flows.gateway_restart(run)
        flows.reset_to_chosen_worker(run)
        flows.sla_probe_outage(run)
        flows.keep_evidence(run)
        flows.archive_and_release(run)
        flows.stop_timeline(run)

    flows.retire_a_worker(run, "worker-a")
    flows.audit_trail(run)
