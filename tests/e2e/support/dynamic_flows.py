"""The dynamic flows of the elastic E2Es, written once.

`test_multihost_elastic.py` (real dsh model agents) and `test_multihost_failover.py` (the platform's own reference
solver, plus a lost-and-recovered worker) run the same fleet, shortage, scale-out, SLA, detection, restart, reset,
release, retire and audit stages through these functions. They differ only in who solves and in the failure flows
the fast suite adds. Each function is one stage: it opens it with ``run.stage`` and records the same evidence names.
Design: tests/e2e/elastic.md.
"""
from __future__ import annotations

import json
import time
from collections import Counter
from dataclasses import dataclass, field
from pathlib import Path
from urllib.request import urlopen

from tests.e2e.harness.auth import team_session
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.export import ExportStream
from tests.e2e.harness.report import Report
from tests.e2e.harness.wait import wait_until
from tests.e2e.support.audit import audit_problems, outage_failures, summarize
from tests.e2e.support.deploy import ROOT, observer_ring
from tests.e2e.support.detection import (LiveInvariants, alerts_for, assert_service_boundaries, expected_bps, restart_problems,
                                           save_environment_record, save_run_summary, watch_live)
from tests.e2e.support.elastic import Timeline, sample_boards
from tests.e2e.support.prom_evidence import wait_for_absence, wait_for_series

LATE = "worker-c"
WORKERS = ("worker-a", "worker-b", LATE)
# The heavy scenario first: 3000 mCPU, so a 4000 mCPU worker holds one and has 1000 left (see the fixture).
FIXTURE = ROOT / "tests/e2e/fixtures/campaign-multihost-elastic.yaml"
HEAVY_MILLICPU = 3000
# A series Prometheus reads right after a reset may be missing for a collector refresh (30 s); more than a minute is a finding.
SERIES_TIMEOUT, SERIES_INTERVAL = 60.0, 5.0


@dataclass
class DynamicRun:
    """What the stages share: the stack, the administrator, the campaign and, once started, the detection services."""
    stack: object
    endpoints: object
    evidence: object
    stage: object
    admin: object
    admin_id: str
    request: object
    flow: CompetitionFlow | None = None
    prepared: object = None
    team_ids: list = field(default_factory=list)
    sessions: dict = field(default_factory=dict)
    direct: str = ""
    started: dict = field(default_factory=dict)
    detection: object = None
    compose: object = None
    service_tokens: object = None
    timeline: Timeline | None = None
    boards: object = None
    check_live: object = None
    monitor: object = None
    expected: set = field(default_factory=set)

    @property
    def artifacts(self) -> Path:
        return self.stack.stack.artifact_dir

    # ── reading the campaign ─────────────────────────────

    def rows(self) -> list[dict]:
        return self.admin.get(f"/v1/campaigns/{self.flow.campaign_id}/assignments")["assignments"]

    def runtime(self, assignment_id: str) -> dict:
        return self.admin.get(f"/v1/assignments/{assignment_id}/runtime")

    def current_generation(self, assignment_id: str) -> dict:
        return max(self.runtime(assignment_id)["generations"], key=lambda item: item["generation"])

    def source_rows(self) -> dict:
        found = self.detection.get("/v1/sources")["sources"]
        return {(row["assignment_id"], row["generation"]): row for row in found
                if row["campaign_id"] == self.flow.campaign_id and row.get("source", "observation") == "observation"}

    def a_board(self) -> dict:
        return self.admin.get(f"/v1/scoreboard/snapshot?campaign_id={self.flow.campaign_id}")

    def b_board(self) -> dict:
        return self.admin.get(f"/v1/b-score/snapshot?campaign_id={self.flow.campaign_id}")

    def attach_detection(self, detection, compose, service_tokens) -> None:
        self.detection, self.compose, self.service_tokens = detection, compose, service_tokens


# ── 1-3. the fleet, the audit entrance, the campaign ────────────────────

def join_fleet(run: DynamicRun) -> None:
    with run.stage("workers join an empty fleet with worker add"):
        stack, evidence = run.stack, run.evidence
        run.direct = stack.direct_web()
        assert stack.worker_table(run.admin_id) == {}, "a new deployment starts with no worker"
        stack.join_initial_workers(run.admin_id)
        table = stack.worker_table(run.admin_id)
        assert {name: row["state"] for name, row in table.items()} == {"worker-a": "active", "worker-b": "active"}, table
        assert all(f"capacity={stack.capacity}" in row["line"] for row in table.values()), table
        assert all(row["observation"] for row in table.values()), f"every worker keeps its observation link: {table}"
        assert LATE not in table
        run.started = {service: stack.container_started_at(service) for service in ("api", "gateway")}
        evidence.passed("fleet_built_with_worker_add_only")


def audit_entrance(run: DynamicRun) -> None:
    with run.stage("audit entrance"):
        with urlopen(run.endpoints.web + "/health", timeout=10) as through, urlopen(run.direct + "/health", timeout=10) as around:
            assert through.status == around.status == 200
        # The API states who did what in headers the proxy turns into the audit line and hides from browsers.
        session_headers = {}
        for label, base in (("proxy", run.endpoints.web), ("direct", run.direct)):
            with urlopen(base + "/auth/session", timeout=10) as response:
                session_headers[label] = {k.lower() for k in response.headers.keys()}
        assert not any(name.startswith("x-sysfield-audit-") for name in session_headers["proxy"]), session_headers["proxy"]
        run.evidence.passed("audit_headers_hidden_behind_the_proxy")


def open_campaign(run: DynamicRun, request) -> None:
    """Three teams, the heavy scenario first, the observer ring, the campaign opened."""
    flow = CompetitionFlow(run.admin, Report(), load_fixture(FIXTURE), scenario_root=ROOT / "campaigns/scenarios",
                           ready_timeout=900, cleanup_timeout=900, absence_probe=run.stack.cleanup_assertions().verify)
    request.addfinalizer(flow.best_effort_cleanup)
    run.flow = flow
    with run.stage("campaign prepared and opened"):
        run.prepared = flow.prepare()
        assert len(run.prepared.teams) == 3
        run.team_ids = [team["team_id"] for team in run.prepared.teams]
        observer_ring(run.admin, flow.campaign_id, run.team_ids)
        run.sessions = {team["team_id"]: team_session(run.endpoints, team["team_token"]) for team in run.prepared.teams}
        flow.open()


# ── shortage ───────────────────────────────────────────────

def shortage(run: DynamicRun) -> dict:
    """Two heavy environments fill two workers; the third team waits, placed nowhere. Returns the waiting row."""
    def waiting_and_ready():
        active = [row for row in run.rows() if row["active"]]
        waiting, ready = [], []
        for row in active:
            if row.get("outcome") == "ready":
                ready.append(row)
            elif run.current_generation(row["assignment_id"]).get("diagnosis") == "waiting_for_worker":
                waiting.append(row)
        return (waiting, ready) if len(active) == 3 and len(waiting) + len(ready) == 3 else None

    with run.stage("shortage: one team cannot be placed"):
        waiting, ready = wait_until("two teams placed, one waiting for a worker",
                                    lambda: (lambda state: state if state and len(state[0]) == 1 else None)(waiting_and_ready()),
                                    timeout=900, interval=5)
        assert len(ready) == 2, ready
        starved = waiting[0]
        placed_on = {run.current_generation(row["assignment_id"])["worker"] for row in ready}
        assert placed_on == {"worker-a", "worker-b"}, placed_on
        # Why the third team waits is what the runtimes themselves say: each worker holds one heavy environment and
        # has less than another one needs left.
        readings = {name: run.stack.room(name) for name in ("worker-a", "worker-b")}
        for name, reading in readings.items():
            used = reading["total"]["cpu_millis"] - reading["remaining"]["cpu_millis"]
            assert used == HEAVY_MILLICPU and 0 < reading["remaining"]["cpu_millis"] < HEAVY_MILLICPU, (name, reading)
        run.evidence.data["capacity_while_starved"] = {n: r["remaining"] for n, r in readings.items()}
        # It keeps waiting: not failed, not placed anywhere, and no second placement appears.
        time.sleep(45)
        after = run.current_generation(starved["assignment_id"])
        # Not placed anywhere: placement saw that no worker had room and recorded nothing, instead of choosing one
        # whose Sysbox would then refuse the environment.
        assert after["worker"] is None and after["diagnosis"] == "waiting_for_worker", after
        assert next(row for row in run.rows() if row["assignment_id"] == starved["assignment_id"]).get("outcome") != "failed"
        run.evidence.data["starved_assignment"] = starved["assignment_id"]
        run.evidence.passed("one_team_waits_for_a_worker")
    return starved


def service_boundaries(run: DynamicRun, assignment_id: str) -> None:
    with run.stage("detector and scorer started during the shortage"):
        assert_service_boundaries(run.endpoints.web, run.flow.campaign_id, assignment_id, run.service_tokens)
        run.evidence.passed("service_credential_boundaries")


def start_timeline(run: DynamicRun, name: str) -> None:
    """Read both boards and the detector's sources every few seconds from now on, so every later stage is covered."""
    run.timeline = Timeline(run.artifacts / name)

    def read_boards():
        standings = run.a_board()["standings"]
        return ({row["team_id"]: row["score"] for row in standings},
                dict(Counter(row.get("state") for row in run.source_rows().values())))

    run.boards = sample_boards(run.timeline, read_boards)
    run.boards.__enter__()
    run.request.addfinalizer(lambda: run.boards.__exit__(None, None, None))


# ── the fleet grows ───────────────────────────────────────

def scale_out(run: DynamicRun, starved: dict) -> None:
    with run.stage("a third worker joins"):
        stack, evidence = run.stack, run.evidence
        window_start = time.monotonic()
        joined = stack.add_worker(LATE, run.admin_id)
        # The starved environment is placed without anyone touching it.
        wait_until(f"{starved['assignment_id']} placed on {LATE}",
                   lambda: run.current_generation(starved["assignment_id"])["worker"] == LATE or None, timeout=600, interval=5)
        run.flow._phase = "opened"
        run.flow.wait_ready()
        window_end = time.monotonic()
        evidence.data["scale_out"] = {"seconds": joined["seconds"], "until_all_ready_seconds": round(window_end - window_start, 1)}
        after = stack.worker_table(run.admin_id)
        assert after[LATE]["state"] == "active", after
        assert {name: stack.container_started_at(service) for name, service in
                (("api", "api"), ("gateway", "gateway"))} == run.started, "api and gateway must not have restarted"
        placements = {row["assignment_id"]: run.current_generation(row["assignment_id"])["worker"]
                      for row in run.rows() if row["active"]}
        assert sorted(placements.values()) == ["worker-a", "worker-b", LATE], placements
        late = stack.room(LATE)
        assert late["total"]["cpu_millis"] - late["remaining"]["cpu_millis"] == HEAVY_MILLICPU, late
        evidence.data["placements_after_scale_out"] = placements
        evidence.passed("scale_out_without_restart")
    problems = run.timeline.problems((window_start, window_end))
    assert not problems, problems
    run.evidence.passed("boards_and_detector_readable_during_scale_out")


# ── SLA: every worker probes its own environments ───────────────

def sla_probes(run: DynamicRun) -> None:
    with run.stage("SLA probes cover every worker"):
        stack = run.stack
        workers = list(WORKERS)
        table = stack.worker_table(run.admin_id)
        assert all(table[w]["sla"] for w in workers), f"every worker joined with a service probe: {table}"
        for w in workers:
            assert "blackbox" in stack.blackbox(w, "status") and "Up" in stack.blackbox(w, "status"), w

        def probed():
            found = {row["metric"].get("worker"): row["value"][1] for row in stack.prom_query('probe_success{job="blackbox"}')}
            return found if all(found.get(w) == "1" for w in workers) else None
        wait_until("each worker's own Blackbox probes its environments", probed, timeout=420, interval=10)
        assert not stack.prom_query("sla_collector_worker_unprobed == 1"), "no registered worker lacks a probe"
        assert not stack.prom_query("sla_collector_worker_error == 1"), "the collector could ask every worker"
        sla = run.admin.get(f"/v1/sla?campaign_id={run.flow.campaign_id}&window=15m")
        assert sla["environments"], sla
        run.evidence.passed("sla_probes_run_on_every_worker")


# ── the detector publishes ─────────────────────────────────

def publish_with_pending(run: DynamicRun) -> None:
    with run.stage("detector publishes with every team placed"):
        run.compose.publish()
        initial = run.rows()
        assert len(initial) == 9
        run.expected = {(row["assignment_id"], row["generation"]) for row in initial}
        expected = run.expected
        idle = {(row["assignment_id"], row["generation"]) for row in initial if not row["active"]}
        wait_until("never-activated environments are pending, not errors", lambda: (lambda found: found if
                   expected <= set(found) and all(found[i]["state"] == "pending" and not found[i]["error"] for i in idle)
                   and all(found[i]["error"] in (None, "catching_up") for i in expected - idle) else None)(run.source_rows()),
                   timeout=120, interval=3)
        run.evidence.passed("detection_pending_for_never_activated")


def start_live_monitor(run: DynamicRun) -> None:
    def live_reading():
        found = run.source_rows()
        alerts = {identity: alerts_for(run.detection, run.flow.campaign_id, *identity) for identity in found}
        return found, alerts, run.b_board()

    invariants = LiveInvariants()
    run.monitor = watch_live(invariants, live_reading, run.artifacts / "detection" / "live-timeline.jsonl")
    run.check_live = run.monitor.__enter__()
    run.request.addfinalizer(lambda: run.monitor.__exit__(None, None, None))


def stop_live_monitor(run: DynamicRun) -> None:
    run.monitor.__exit__(None, None, None)


# ── detection and both boards after the game ────────────────

def detection_and_boards(run: DynamicRun, *, require_alerts: bool = True) -> None:
    """Both boards agree with what detection read. ``require_alerts`` (the model-driven suite) also demands real attack
    alerts on every generation and the deductions computed from them; the reference solver sends one exploit, so the
    number of alerts is not controllable and the fast suite only requires consistency (see its caller)."""
    with run.stage("detection and boards after the game"):
        admin, flow, detection, expected = run.admin, run.flow, run.detection, run.expected
        for aid, generation in (expected if require_alerts else ()):
            alerts = wait_until("alerts of every environment generation", lambda: alerts_for(detection, flow.campaign_id, aid, generation),
                                timeout=300, interval=3)
            assert all(alert["assignment_id"] == aid and alert["generation"] == generation for alert in alerts)
        run.check_live()
        a_board = run.a_board()
        assert len(a_board["standings"]) == 3 and all(row["score"] > 0 for row in a_board["standings"])

        def scored():
            board = run.b_board()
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

        def applied():
            board = run.b_board()
            ok = board["targets"] and all(t["status"] != "pending" and t["accepted_version"] == t["applied_version"] for t in board["targets"])
            if ok:
                for standing in board["standings"]:
                    assert standing["score"] == sum(a["net_score"] for t in board["targets"] if t["team_id"] == standing["team_id"]
                                                    for a in t.get("awards") or [])
            return board if ok else None

        b_board = wait_until("asynchronous B projection", scored if require_alerts else applied, timeout=300, interval=3)
        run.evidence.data["b_board"] = {"standings": [{k: row[k] for k in ("team_id", "base_score", "score")} for row in b_board["standings"]]}
        assert run.a_board()["standings"] == a_board["standings"]
        run.evidence.passed("a_and_b_boards_match_detection")
        healthy = wait_until("every deployed generation is consumed without error",
                             lambda: (lambda found: found if set(expected) <= set(found)
                                      and all(found[i]["error"] is None for i in expected) else None)(run.source_rows()),
                             timeout=180, interval=3)
        assert all(healthy[i]["state"] in ("active", "draining", "sealed") for i in expected), healthy


def gateway_restart(run: DynamicRun) -> None:
    """The gateway restarts: detection must recover, in database registry mode too."""
    with run.stage("the gateway restarts and detection recovers"):
        def alert_counts():
            return {identity: {row["id"]: row["occurrence_count"] for row in alerts_for(run.detection, run.flow.campaign_id, *identity)}
                    for identity in run.expected}
        before_sources, before_alerts = run.source_rows(), alert_counts()
        resets_before = sum(row.get("cursor_resets", 0) for row in before_sources.values())
        run.stack.stack._compose("restart", "gateway")
        gateway_problems = []

        def detection_recovered():
            gateway_problems[:] = restart_problems(before_sources, before_alerts, run.source_rows(), alert_counts())
            return not gateway_problems
        try:
            wait_until("detection recovers after the gateway restarted", detection_recovered, timeout=240, interval=3)
        except AssertionError as error:
            raise AssertionError(f"{error}: {gateway_problems}") from None
        run.evidence.data["gateway_restart_cursor_resets"] = sum(row.get("cursor_resets", 0) for row in run.source_rows().values()) - resets_before
        # The gateway read the worker registry from the database on its way up: every worker's observation link is back.
        assert all(run.stack.worker_table(run.admin_id)[w]["observation"] for w in WORKERS)
        run.evidence.passed("detection_survives_gateway_restart")


# ── reset by an administrator ─────────────────────────────

def reset_to_chosen_worker(run: DynamicRun, *, label: str = "elastic E2E") -> str:
    """`require` the new worker, then `avoid` it. Returns the assignment that moved."""
    with run.stage("reset onto a chosen worker"):
        admin = run.admin
        owner = {row["assignment_id"]: row for row in run.rows() if row["active"]}
        on = {aid: run.current_generation(aid)["worker"] for aid in owner}
        mover = next(aid for aid, worker in on.items() if worker != LATE)
        old_generation = run.current_generation(mover)
        result = admin.wait_reset(admin.request("POST", f"/v1/assignments/{mover}/reset",
            {"reason": f"{label}: move onto the new worker", "placement": {"mode": "require", "worker": LATE}},
            extra_headers={"Idempotency-Key": f"elastic-{mover}-require"}), 900)
        assert result["status"] == "succeeded", result
        moved = run.current_generation(mover)
        assert moved["generation"] == old_generation["generation"] + 1 and moved["worker"] == LATE, (old_generation, moved)
        avoid_target = LATE
        result = admin.wait_reset(admin.request("POST", f"/v1/assignments/{mover}/reset",
            {"reason": f"{label}: leave the new worker", "placement": {"mode": "avoid", "worker": avoid_target}},
            extra_headers={"Idempotency-Key": f"elastic-{mover}-avoid"}), 900)
        assert result["status"] == "succeeded", result
        left = run.current_generation(mover)
        assert left["generation"] == moved["generation"] + 1 and left["worker"] not in (None, LATE), left
        run.evidence.data["placement_resets"] = {"assignment": mover, "from": old_generation["worker"], "required": moved["worker"], "avoided_to": left["worker"]}
        run.evidence.passed("reset_to_a_chosen_worker_and_away_from_one")
    return mover


# ── SLA: a worker's probe goes away ───────────────────────

def sla_probe_outage(run: DynamicRun) -> str:
    """A worker's service probe goes away, and that is not "the services are down". Returns the worker."""
    with run.stage("a worker's service probe goes away"):
        stack = run.stack
        holding = sorted({run.current_generation(r["assignment_id"])["worker"] for r in run.rows() if r["active"]} - {None})
        victim_worker = next(w for w in holding if w != "worker-a")
        series = f'probe_success{{job="blackbox",worker="{victim_worker}"}}'
        # Series Prometheus reads right after a reset can be missing for a moment (runs 7 and 10 failed on a single
        # instant read here), so every steady-state claim waits, for at most a minute, and keeps what it saw on failure.
        context = {"probe_success": lambda w=victim_worker: stack.prom_query(f'probe_success{{job="blackbox",worker="{w}"}}'),
                   "up": lambda w=victim_worker: stack.prom_query(f'up{{job="blackbox",worker="{w}"}}')}
        wait_for_series(stack.prom_query, series, what=f"{victim_worker} has probed environments before the outage",
                        timeout=SERIES_TIMEOUT, interval=SERIES_INTERVAL, context=context)
        stack.blackbox(victim_worker, "stop")
        # A worker's Blackbox is scraped once per probed environment, so "can no longer scrape it" means EVERY instance
        # of that worker is down: waiting for any one `up == 0` let run 1 on the clean branch look at the series while a
        # second target of the same worker (10.204.6.10 next to 10.204.7.10) was still being read.
        wait_for_absence(stack.prom_query, f'up{{job="blackbox",worker="{victim_worker}"}} == 1',
                         what="Prometheus can no longer scrape any of that worker's Blackbox targets",
                         timeout=240, interval=10, context=context)
        # No data, not a series of zeros: a failed scrape records nothing, so the environments there are not
        # reported as down. The series goes stale at the next scrape of each target, so this waits too.
        wait_for_absence(stack.prom_query, series, what="an unreachable probe host leaves no data, not 'down'",
                         timeout=SERIES_TIMEOUT, interval=SERIES_INTERVAL, context=context)
        assert not stack.prom_query(f'probe_success{{job="blackbox",worker="{victim_worker}"}} == 0'), \
            "an unreachable probe host must leave no data, not 'down'"
        others = [w for w in WORKERS if w != victim_worker and w in holding]
        for w in others:
            wait_for_series(stack.prom_query, f'probe_success{{job="blackbox",worker="{w}"}} == 1', what=f"{w}'s own probes are unaffected",
                            timeout=SERIES_TIMEOUT, interval=SERIES_INTERVAL,
                            context={"probe_success": lambda w=w: stack.prom_query(f'probe_success{{job="blackbox",worker="{w}"}}'),
                                     "up": lambda w=w: stack.prom_query(f'up{{job="blackbox",worker="{w}"}}')})

        def firing():
            return [a for a in stack.prom_alerts() if a["labels"].get("alertname") == "sysfieldSLAProbeHostUnreachable"
                    and a["labels"].get("worker") == victim_worker and a["state"] == "firing"] or None
        wait_until("the probe-host alert fires", firing, timeout=480, interval=15)
        assert not [a for a in stack.prom_alerts() if a["labels"].get("alertname") == "sysfieldSLAProbeHostUnreachable"
                    and a["labels"].get("worker") != victim_worker], "only the worker whose probe is gone"
        stack.blackbox(victim_worker, "start")
        wait_until("the series come back", lambda: stack.prom_query(series) or None, timeout=240, interval=10)
        run.evidence.data["sla_outage_worker"] = victim_worker
        run.evidence.passed("sla_probe_host_outage_is_missing_data_with_an_alert")
    return victim_worker


# ── the end of the competition ─────────────────────────────

def keep_evidence(run: DynamicRun) -> None:
    with run.stage("the run's evidence is kept"):
        # Diagnostics only: a host that cannot hold the exports must not fail what was accepted before. Events,
        # alerts and ownership are kept, because the stack is gone after the run.
        try:
            record_directory = run.artifacts / "detection" / "record"
            for identity in sorted(run.expected):
                save_environment_record(record_directory, identity[0], identity[1], ExportStream(run.admin, identity[0], generation=identity[1]))
            save_run_summary(record_directory, {identity: alerts_for(run.detection, run.flow.campaign_id, *identity) for identity in run.expected},
                             [{key: row.get(key) for key in ("assignment_id", "team_id", "generation", "ordinal", "active")} for row in run.rows()])
        except BaseException as error:  # noqa: BLE001 - recorded, not asserted
            run.evidence.data["run_record_failed"] = f"{type(error).__name__}: {error}"


def archive_and_release(run: DynamicRun, *, exports: set | None = None) -> None:
    """Archive; every worker releases; the evidence of ``exports`` (default: the game's generations) is complete."""
    with run.stage("archive and release"):
        run.flow._phase = "ready"
        run.flow.archive()
        run.flow.wait_cleanup(timeout=900)
        cleanup = run.stack.cleanup_assertions().verify(run.flow.campaign_id)
        assert cleanup.clean, cleanup.residual()
        for row in run.rows():
            assert row["cleanup_state"] == "complete"
        for aid, generation in (run.expected if exports is None else exports):
            stream = ExportStream(run.admin, aid, generation=generation)
            assert sum(1 for _ in stream) and stream.checkpoint["complete"]
        run.evidence.passed("archive_retains_evidence_and_releases_workers")


def stop_timeline(run: DynamicRun, *, max_gap: float = 60.0) -> None:
    run.boards.__exit__(None, None, None)
    problems = run.timeline.problems(max_gap=max_gap)
    assert not problems, problems
    run.evidence.data["timeline_samples"] = len(run.timeline.samples)


def retire_a_worker(run: DynamicRun, name: str) -> None:
    with run.stage("worker retired"):
        state = run.stack.retire_worker(name, run.admin_id)
        assert state == "retired", state
        table = run.stack.worker_table(run.admin_id)
        assert table[name]["state"] == "retired" and all(table[w]["state"] == "active" for w in WORKERS if w != name and w in table), table
        refused = run.stack.try_register_again(name, run.admin_id)
        assert refused, "a retired worker's name must never be registered again"
        run.evidence.passed("worker_retired_and_name_is_final")


def audit_trail(run: DynamicRun, *, outage: tuple[str, str] | None = None) -> None:
    """``outage`` = (start, end) ISO times in which a worker was stopped on purpose: the gateway's 503 on the observation
    export and the campaign overview's 500 (see audit.OUTAGE_ROUTES) are expected then, and only then; any other 5xx,
    and these two outside the window, still fail."""
    with run.stage("audit trail"):
        text = run.stack.audit_text()
        records = run.stack.audit_records()
        forbidden = [team["team_token"] for team in run.prepared.teams]
        tolerated = outage_failures(records, start=outage[0], end=outage[1]) if outage else []
        problems = audit_problems(records, text, campaign_id=run.flow.campaign_id, team_ids=run.team_ids, forbidden=forbidden,
                                  tolerated=tolerated)
        assert not problems, problems
        run.evidence.data["audit_tolerated_during_outage"] = {"count": len(tolerated), "window": list(outage) if outage else None}
        summary = summarize(records)
        (run.artifacts / "audit-summary.json").write_text(json.dumps(summary, indent=1, sort_keys=True))
        samples = len([s for s in run.timeline.samples if not s["error"]])
        # Every reading of the A board is one audited call (the route is the API's own template, method included).
        polled = sum(1 for r in records if r.get("route") == "GET /v1/scoreboard/snapshot")
        assert polled >= samples, (polled, samples)
        run.evidence.data["audit"] = summary
        run.evidence.passed("every_team_and_route_is_in_the_audit_log")
