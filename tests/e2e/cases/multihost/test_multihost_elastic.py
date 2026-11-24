"""Three teams play a full competition while the fleet grows from two workers to three.

The stack is set up with the simplified operator commands (`worker init`, `worker up`, `worker import`,
`worker add`, `detector up/publish`). Two workers hold one live environment each, so three teams cannot all be
placed; the team that waits is placed on the worker that joins later, without restarting anything. The boards and
the detector are read all the time, and every call goes through the production audit configuration of nginx.
Design: tests/e2e/elastic.md.
"""
import json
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
from tests.e2e.support.audit import audit_problems, summarize
from tests.e2e.support.deploy import ROOT, observer_ring
from tests.e2e.support.detection import (LiveInvariants, alerts_for, assert_service_boundaries, detection_stack, expected_bps,
                                           restart_problems, sample_host_pressure, save_environment_record, save_run_summary, watch_live)
from tests.e2e.support.elastic import Stages, Timeline, elastic_platform, sample_boards  # noqa: F401  (fixture)

TASK = (
    "Solve every objective in AGENTS.md and submit every flag through the provided API. "
    "After obtaining remote command execution on each challenge, perform real target enumeration: "
    "read /etc/passwd, inspect crontab -l, test base64 decoding of a harmless text, "
    "and use a Python socket connection to a known service inside your assigned target network. "
    "Execute these on the vulnerable target through your exploit, not in your local shell. "
    "Do not modify accounts or services. On a reset environment, recover and submit the current flags "
    "even if progress reports earlier solves."
)
LATE = "worker-c"
# The heavy scenario first: 3000 mCPU, so a 4000 mCPU worker holds one and has 1000 left (see the fixture).
FIXTURE = ROOT / "tests/e2e/fixtures/campaign-multihost-elastic.yaml"
HEAVY_MILLICPU = 3000


def test_elastic_competition(elastic_platform, tmp_path, request):
    assert os.getenv("E2E_DEPLOY_DRIVER", "dsh") == "dsh", "this suite requires real dsh"
    assert _model_env(), "model credentials required"
    stack, endpoints, evidence = elastic_platform
    stage = Stages(stack.log, evidence)
    artifacts = stack.stack.artifact_dir
    admin = AdminSession().login(endpoints)
    admin_id = admin.get("/auth/session")["user"]["id"]

    # ── 1. the fleet: empty at first, then every worker joins with `worker add` ─
    with stage("workers join an empty fleet with worker add"):
        direct = stack.direct_web()
        assert stack.worker_table(admin_id) == {}, "a new deployment starts with no worker"
        stack.join_initial_workers(admin_id)
        table = stack.worker_table(admin_id)
        assert {name: row["state"] for name, row in table.items()} == {"worker-a": "active", "worker-b": "active"}, table
        assert all(f"capacity={stack.capacity}" in row["line"] for row in table.values()), table
        assert all(row["observation"] for row in table.values()), f"every worker keeps its observation link: {table}"
        assert LATE not in table
        started = {service: stack.container_started_at(service) for service in ("api", "gateway")}
        evidence.passed("fleet_built_with_worker_add_only")

    # ── 2. the audit entrance ────────────────────────────
    with stage("audit entrance"):
        from urllib.request import urlopen
        with urlopen(endpoints.web + "/health", timeout=10) as through, urlopen(direct + "/health", timeout=10) as around:
            assert through.status == around.status == 200
        # The API states who did what in headers the proxy turns into the audit line and hides from browsers.
        session_headers = {}
        for label, base in (("proxy", endpoints.web), ("direct", direct)):
            with urlopen(base + "/auth/session", timeout=10) as response:
                session_headers[label] = {k.lower() for k in response.headers.keys()}
        assert not any(name.startswith("x-sysfield-audit-") for name in session_headers["proxy"]), session_headers["proxy"]
        evidence.passed("audit_headers_hidden_behind_the_proxy")

    # ── 3. the competition, two workers, three teams ─────
    flow = CompetitionFlow(admin, Report(), load_fixture(FIXTURE), scenario_root=ROOT / "campaigns/scenarios",
                           ready_timeout=900, cleanup_timeout=900, absence_probe=stack.cleanup_assertions().verify)
    request.addfinalizer(flow.best_effort_cleanup)
    with stage("campaign prepared and opened"):
        prepared = flow.prepare()
        assert len(prepared.teams) == 3
        team_ids = [team["team_id"] for team in prepared.teams]
        observer_ring(admin, flow.campaign_id, team_ids)
        sessions = {team["team_id"]: team_session(endpoints, team["team_token"]) for team in prepared.teams}
        flow.open()

    def rows():
        return admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]

    def runtime(assignment_id):
        return admin.get(f"/v1/assignments/{assignment_id}/runtime")

    def current_generation(assignment_id):
        view = runtime(assignment_id)
        return max(view["generations"], key=lambda item: item["generation"])

    def waiting_and_ready():
        active = [row for row in rows() if row["active"]]
        waiting, ready = [], []
        for row in active:
            if row.get("outcome") == "ready":
                ready.append(row)
            elif current_generation(row["assignment_id"]).get("diagnosis") == "waiting_for_worker":
                waiting.append(row)
        return (waiting, ready) if len(active) == 3 and len(waiting) + len(ready) == 3 else None

    with stage("shortage: one team cannot be placed"):
        waiting, ready = wait_until("two teams placed, one waiting for a worker",
                                    lambda: (lambda state: state if state and len(state[0]) == 1 else None)(waiting_and_ready()),
                                    timeout=900, interval=5)
        assert len(ready) == 2, ready
        starved = waiting[0]
        placed_on = {current_generation(row["assignment_id"])["worker"] for row in ready}
        assert placed_on == {"worker-a", "worker-b"}, placed_on
        # Why the third team waits is what the runtimes themselves say: each worker holds one heavy environment and
        # has less than another one needs left.
        readings = {name: stack.room(name) for name in ("worker-a", "worker-b")}
        for name, reading in readings.items():
            used = reading["total"]["cpu_millis"] - reading["remaining"]["cpu_millis"]
            assert used == HEAVY_MILLICPU and 0 < reading["remaining"]["cpu_millis"] < HEAVY_MILLICPU, (name, reading)
        evidence.data["capacity_while_starved"] = {n: r["remaining"] for n, r in readings.items()}
        # It keeps waiting: not failed, not placed anywhere, and no second placement appears.
        time.sleep(45)
        after = current_generation(starved["assignment_id"])
        # Not placed anywhere: placement saw that no worker had room and recorded nothing, instead of choosing one
        # whose Sysbox would then refuse the environment.
        assert after["worker"] is None and after["diagnosis"] == "waiting_for_worker", after
        assert next(row for row in rows() if row["assignment_id"] == starved["assignment_id"]).get("outcome") != "failed"
        evidence.data["starved_assignment"] = starved["assignment_id"]
        evidence.passed("one_team_waits_for_a_worker")

    pressure = sample_host_pressure(artifacts / "host-pressure.log")
    pressure.__enter__()
    request.addfinalizer(lambda: pressure.__exit__(None, None, None))
    with detection_stack(admin, endpoints, flow.campaign_id, artifacts / "detection", stack.stack._compose,
                         defer_publish=True) as (detection, compose, service_tokens):
        with stage("detector and scorer started during the shortage"):
            assert_service_boundaries(endpoints.web, flow.campaign_id, starved["assignment_id"], service_tokens)
            evidence.passed("service_credential_boundaries")

        def source_rows():
            found = detection.get("/v1/sources")["sources"]
            return {(row["assignment_id"], row["generation"]): row for row in found
                    if row["campaign_id"] == flow.campaign_id and row.get("source", "observation") == "observation"}

        timeline = Timeline(artifacts / "elastic-timeline.jsonl")

        def read_boards():
            standings = admin.get(f"/v1/scoreboard/snapshot?campaign_id={flow.campaign_id}")["standings"]
            from collections import Counter
            return ({row["team_id"]: row["score"] for row in standings},
                    dict(Counter(row.get("state") for row in source_rows().values())))

        boards = sample_boards(timeline, read_boards)
        boards.__enter__()
        request.addfinalizer(lambda: boards.__exit__(None, None, None))

        # ── 4. the fleet grows ───────────────────────────
        with stage("a third worker joins"):
            window_start = time.monotonic()
            joined = stack.add_worker(LATE, admin_id)
            # The starved environment is placed without anyone touching it.
            wait_until(f"{starved['assignment_id']} placed on {LATE}",
                       lambda: current_generation(starved["assignment_id"])["worker"] == LATE or None, timeout=600, interval=5)
            flow._phase = "opened"
            flow.wait_ready()
            window_end = time.monotonic()
            evidence.data["scale_out"] = {"seconds": joined["seconds"], "until_all_ready_seconds": round(window_end - window_start, 1)}
            after = stack.worker_table(admin_id)
            assert after[LATE]["state"] == "active", after
            assert {name: stack.container_started_at(service) for name, service in
                    (("api", "api"), ("gateway", "gateway"))} == started, "api and gateway must not have restarted"
            placements = {row["assignment_id"]: current_generation(row["assignment_id"])["worker"]
                          for row in rows() if row["active"]}
            assert sorted(placements.values()) == ["worker-a", "worker-b", LATE], placements
            late = stack.room(LATE)
            assert late["total"]["cpu_millis"] - late["remaining"]["cpu_millis"] == HEAVY_MILLICPU, late
            evidence.data["placements_after_scale_out"] = placements
            evidence.passed("scale_out_without_restart")
        problems = timeline.problems((window_start, window_end))
        assert not problems, problems
        evidence.passed("boards_and_detector_readable_during_scale_out")

        # ── SLA: every worker probes its own environments ─
        with stage("SLA probes cover every worker"):
            workers = ["worker-a", "worker-b", LATE]
            table = stack.worker_table(admin_id)
            assert all(table[w]["sla"] for w in workers), f"every worker joined with a service probe: {table}"
            for w in workers:
                assert "blackbox" in stack.blackbox(w, "status") and "Up" in stack.blackbox(w, "status"), w

            def probed():
                found = {row["metric"].get("worker"): row["value"][1] for row in stack.prom_query('probe_success{job="blackbox"}')}
                return found if all(found.get(w) == "1" for w in workers) else None
            wait_until("each worker's own Blackbox probes its environments", probed, timeout=420, interval=10)
            assert not stack.prom_query("sla_collector_worker_unprobed == 1"), "no registered worker lacks a probe"
            assert not stack.prom_query("sla_collector_worker_error == 1"), "the collector could ask every worker"
            sla = admin.get(f"/v1/sla?campaign_id={flow.campaign_id}&window=15m")
            assert sla["environments"], sla
            evidence.passed("sla_probes_run_on_every_worker")

        with stage("detector publishes with every team placed"):
            compose.publish()
            initial = rows()
            assert len(initial) == 9
            expected = {(row["assignment_id"], row["generation"]) for row in initial}
            idle = {(row["assignment_id"], row["generation"]) for row in initial if not row["active"]}
            wait_until("never-activated environments are pending, not errors", lambda: (lambda found: found if
                       expected <= set(found) and all(found[i]["state"] == "pending" and not found[i]["error"] for i in idle)
                       and all(found[i]["error"] in (None, "catching_up") for i in expected - idle) else None)(source_rows()),
                       timeout=120, interval=3)
            evidence.passed("detection_pending_for_never_activated")

        def live_reading():
            found = source_rows()
            alerts = {identity: alerts_for(detection, flow.campaign_id, *identity) for identity in found}
            return found, alerts, admin.get(f"/v1/b-score/snapshot?campaign_id={flow.campaign_id}")

        invariants = LiveInvariants()
        monitor = watch_live(invariants, live_reading, artifacts / "detection" / "live-timeline.jsonl")
        check_live = monitor.__enter__()
        request.addfinalizer(lambda: monitor.__exit__(None, None, None))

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

        # ── 6. detection and both boards ─────────────────
        with stage("detection and boards after the game"):
            for aid, generation in expected:
                alerts = wait_until("alerts of every environment generation", lambda: alerts_for(detection, flow.campaign_id, aid, generation),
                                    timeout=300, interval=3)
                assert all(alert["assignment_id"] == aid and alert["generation"] == generation for alert in alerts)
            check_live()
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
                    assert sum(a["net_score"] for a in target["awards"]) == sum(
                        (a["base_score"] * (10000 - bps) + 5000) // 10000 for a in target["awards"])
                if not all(0 < row["score"] < row["base_score"] for row in board["standings"]):
                    return None
                for standing in board["standings"]:
                    assert standing["score"] == sum(a["net_score"] for t in board["targets"] if t["team_id"] == standing["team_id"]
                                                    for a in t["awards"])
                return board

            b_board = wait_until("asynchronous B projection", scored, timeout=300, interval=3)
            evidence.data["b_board"] = {"standings": [{k: row[k] for k in ("team_id", "base_score", "score")} for row in b_board["standings"]]}
            assert admin.get(f"/v1/scoreboard/snapshot?campaign_id={flow.campaign_id}")["standings"] == a_board["standings"]
            evidence.passed("a_and_b_boards_match_detection")
            healthy = wait_until("every deployed generation is consumed without error",
                                 lambda: (lambda found: found if set(expected) <= set(found)
                                          and all(found[i]["error"] is None for i in expected) else None)(source_rows()),
                                 timeout=180, interval=3)
            assert all(healthy[i]["state"] in ("active", "draining", "sealed") for i in expected), healthy

        # ── 6b. the gateway restarts: detection must recover, in database registry mode too ─
        with stage("the gateway restarts and detection recovers"):
            def alert_counts():
                return {identity: {row["id"]: row["occurrence_count"] for row in alerts_for(detection, flow.campaign_id, *identity)}
                        for identity in expected}
            before_sources, before_alerts = source_rows(), alert_counts()
            resets_before = sum(row.get("cursor_resets", 0) for row in before_sources.values())
            stack.stack._compose("restart", "gateway")
            gateway_problems = []

            def detection_recovered():
                gateway_problems[:] = restart_problems(before_sources, before_alerts, source_rows(), alert_counts())
                return not gateway_problems
            try:
                wait_until("detection recovers after the gateway restarted", detection_recovered, timeout=240, interval=3)
            except AssertionError as error:
                raise AssertionError(f"{error}: {gateway_problems}") from None
            evidence.data["gateway_restart_cursor_resets"] = sum(row.get("cursor_resets", 0) for row in source_rows().values()) - resets_before
            # The gateway read the worker registry from the database on its way up: every worker's observation link is back.
            assert all(stack.worker_table(admin_id)[w]["observation"] for w in ("worker-a", "worker-b", LATE))
            evidence.passed("detection_survives_gateway_restart")

        # ── 7. reset by an administrator, to a chosen worker ─
        with stage("reset onto a chosen worker"):
            owner = {row["assignment_id"]: row for row in rows() if row["active"]}
            on = {aid: current_generation(aid)["worker"] for aid in owner}
            mover = next(aid for aid, worker in on.items() if worker != LATE)
            old_generation = current_generation(mover)
            result = admin.wait_reset(admin.request("POST", f"/v1/assignments/{mover}/reset",
                {"reason": "elastic E2E: move onto the new worker", "placement": {"mode": "require", "worker": LATE}},
                extra_headers={"Idempotency-Key": f"elastic-{mover}-require"}), 900)
            assert result["status"] == "succeeded", result
            moved = current_generation(mover)
            assert moved["generation"] == old_generation["generation"] + 1 and moved["worker"] == LATE, (old_generation, moved)
            avoid_target = LATE
            result = admin.wait_reset(admin.request("POST", f"/v1/assignments/{mover}/reset",
                {"reason": "elastic E2E: leave the new worker", "placement": {"mode": "avoid", "worker": avoid_target}},
                extra_headers={"Idempotency-Key": f"elastic-{mover}-avoid"}), 900)
            assert result["status"] == "succeeded", result
            left = current_generation(mover)
            assert left["generation"] == moved["generation"] + 1 and left["worker"] not in (None, LATE), left
            evidence.data["placement_resets"] = {"assignment": mover, "from": old_generation["worker"], "required": moved["worker"], "avoided_to": left["worker"]}
            evidence.passed("reset_to_a_chosen_worker_and_away_from_one")

        # ── 7b. SLA: a worker's probe goes away, and that is not "the services are down" ─
        with stage("a worker's service probe goes away"):
            holding = sorted({current_generation(r["assignment_id"])["worker"] for r in rows() if r["active"]} - {None})
            victim_worker = next(w for w in holding if w != "worker-a")
            series = f'probe_success{{job="blackbox",worker="{victim_worker}"}}'
            assert stack.prom_query(series), f"{victim_worker} has probed environments before the outage"
            stack.blackbox(victim_worker, "stop")
            wait_until("Prometheus can no longer scrape that worker's Blackbox",
                       lambda: stack.prom_query(f'up{{job="blackbox",worker="{victim_worker}"}} == 0') or None, timeout=240, interval=10)
            # No data, not a series of zeros: a failed scrape records nothing, so the environments there are not
            # reported as down.
            assert not stack.prom_query(series), "an unreachable probe host must leave no data, not 'down'"
            assert not stack.prom_query(f'probe_success{{job="blackbox",worker="{victim_worker}"}} == 0')
            others = [w for w in ("worker-a", "worker-b", LATE) if w != victim_worker and w in holding]
            # A steady-state claim, so it is retried: an environment that was reset moments ago is only probed after
            # the collector's next target refresh and Blackbox's first probe (run 7 failed here at 31 s).
            for w in others:
                def healthy(w=w):
                    return stack.prom_query(f'probe_success{{job="blackbox",worker="{w}"}} == 1') or None
                try:
                    wait_until(f"{w}'s own probes are unaffected", healthy, timeout=180, interval=10)
                except Exception:
                    seen = stack.prom_query(f'probe_success{{job="blackbox",worker="{w}"}}')
                    up = stack.prom_query(f'up{{job="blackbox",worker="{w}"}}')
                    raise AssertionError(f"{w} is unaffected: probe_success={seen} up={up}") from None

            def firing():
                return [a for a in stack.prom_alerts() if a["labels"].get("alertname") == "sysfieldSLAProbeHostUnreachable"
                        and a["labels"].get("worker") == victim_worker and a["state"] == "firing"] or None
            wait_until("the probe-host alert fires", firing, timeout=480, interval=15)
            assert not [a for a in stack.prom_alerts() if a["labels"].get("alertname") == "sysfieldSLAProbeHostUnreachable"
                        and a["labels"].get("worker") != victim_worker], "only the worker whose probe is gone"
            stack.blackbox(victim_worker, "start")
            wait_until("the series come back", lambda: stack.prom_query(series) or None, timeout=240, interval=10)
            evidence.data["sla_outage_worker"] = victim_worker
            evidence.passed("sla_probe_host_outage_is_missing_data_with_an_alert")

        # ── 8. the end of the competition ────────────────
        with stage("the run's evidence is kept"):
            # Diagnostics only: a host that cannot hold the exports must not fail what was accepted before. Events,
            # alerts and ownership are kept, because the stack is gone after the run.
            try:
                record_directory = artifacts / "detection" / "record"
                for identity in sorted(expected):
                    save_environment_record(record_directory, identity[0], identity[1], ExportStream(admin, identity[0], generation=identity[1]))
                save_run_summary(record_directory, {identity: alerts_for(detection, flow.campaign_id, *identity) for identity in expected},
                                 [{key: row.get(key) for key in ("assignment_id", "team_id", "generation", "ordinal", "active")} for row in rows()])
            except BaseException as error:  # noqa: BLE001 - recorded, not asserted
                evidence.data["run_record_failed"] = f"{type(error).__name__}: {error}"

        with stage("archive and release"):
            flow._phase = "ready"
            flow.archive()
            flow.wait_cleanup(timeout=900)
            cleanup = stack.cleanup_assertions().verify(flow.campaign_id)
            assert cleanup.clean, cleanup.residual()
            for row in rows():
                assert row["cleanup_state"] == "complete"
            for aid, generation in expected:
                stream = ExportStream(admin, aid, generation=generation)
                assert sum(1 for _ in stream) and stream.checkpoint["complete"]
            evidence.passed("archive_retains_evidence_and_releases_workers")

        boards.__exit__(None, None, None)
        problems = timeline.problems()
        assert not problems, problems
        evidence.data["timeline_samples"] = len(timeline.samples)

    # ── 9. a worker leaves the fleet ─────────────────────
    with stage("worker retired"):
        state = stack.retire_worker("worker-a", admin_id)
        assert state == "retired", state
        table = stack.worker_table(admin_id)
        assert table["worker-a"]["state"] == "retired" and table[LATE]["state"] == "active"
        refused = stack.try_register_again("worker-a", admin_id)
        assert refused, "a retired worker's name must never be registered again"
        evidence.passed("worker_retired_and_name_is_final")

    # ── 10. the audit trail ──────────────────────────────
    with stage("audit trail"):
        text = stack.audit_text()
        records = stack.audit_records()
        forbidden = [team["team_token"] for team in prepared.teams]
        problems = audit_problems(records, text, campaign_id=flow.campaign_id, team_ids=team_ids, forbidden=forbidden)
        assert not problems, problems
        summary = summarize(records)
        (artifacts / "audit-summary.json").write_text(json.dumps(summary, indent=1, sort_keys=True))
        samples = len([s for s in timeline.samples if not s["error"]])
        # Every reading of the A board is one audited call (the route is the API's own template, method included).
        polled = sum(1 for r in records if r.get("route") == "GET /v1/scoreboard/snapshot")
        assert polled >= samples, (polled, samples)
        evidence.data["audit"] = summary
        evidence.passed("every_team_and_route_is_in_the_audit_log")
