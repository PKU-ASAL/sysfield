"""The elastic competition with the platform's own reference solver (no dsh, no model), plus a lost-and-recovered worker.

Every dynamic flow of the full suite (test_multihost_elastic.py) runs here through the same functions
(tests/e2e/support/dynamic_flows.py): an empty fleet built with `worker add`, the audit entrance, a capacity shortage with
one team waiting, scale-out without restarting api or gateway, SLA probes on every worker, detection pending for
never-activated environments, service credential boundaries, gateway restart, reset to a chosen worker and away from
one, a worker's probe host going away, archive and release, retirement and the audit trail. Only the solving differs:
here the reference solver takes each flag from inside a worker guest instead of a model working through dsh.

What this suite adds, and the full suite does not have:

1. a worker whose whole stack disappears: a reset that depends on it waits and does not guess;
2. after the administrator acknowledges the residue, the reset places the new generation elsewhere, the new flag works
   and the old one is rejected, and the detector and both boards stay readable meanwhile;
3. when the worker comes back its own evidence resolves the residue and nothing of the old generation remains;
4. a worker still holding an unreleased generation cannot be retired; after archive it can, and its name is final.

Design notes: tests/e2e/elastic.md.
"""
from __future__ import annotations

import tempfile
import time
from datetime import datetime, timedelta, timezone
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from tests.e2e.harness.auth import AdminSession
from tests.e2e.harness.export import ExportStream
from tests.e2e.harness.wait import wait_until
from tests.e2e.support import dynamic_flows as flows
from tests.e2e.support.deploy import solve_guest_team
from tests.e2e.support.detection import detection_stack
from tests.e2e.support.elastic import Stages, failover_platform  # noqa: F401  (fixture)
from tests.e2e.support.lifecycle import read_flag, submit


def test_failover_and_scale_out_without_dsh(failover_platform, tmp_path, request):
    stack, endpoints, evidence = failover_platform
    stage = Stages(stack.log, evidence, on_failure=stack.capture_prometheus)
    artifacts = stack.stack.artifact_dir
    admin = AdminSession().login(endpoints)
    run = flows.DynamicRun(stack=stack, endpoints=endpoints, evidence=evidence, stage=stage, admin=admin,
                           admin_id=admin.get("/auth/session")["user"]["id"], request=request)
    work = Path(tempfile.mkdtemp(prefix="sysfield-failover-", dir=tmp_path))

    def generations(aid: str) -> dict[int, dict]:
        return {item["generation"]: item for item in run.runtime(aid)["generations"]}

    flows.join_fleet(run)
    flows.audit_entrance(run)
    flows.open_campaign(run, request)
    flow, prepared = run.flow, run.prepared
    starved = flows.shortage(run)

    with detection_stack(admin, endpoints, flow.campaign_id, artifacts / "detection", stack.stack._compose,
                         defer_publish=True) as (detection, compose, service_tokens):
        run.attach_detection(detection, compose, service_tokens)
        flows.service_boundaries(run, starved["assignment_id"])
        flows.start_timeline(run, "failover-timeline.jsonl")
        flows.scale_out(run, starved)
        flows.sla_probes(run)
        flows.publish_with_pending(run)
        flows.start_live_monitor(run)

        def healthy(identities, *, allow=("catching_up",)):
            """The given (assignment, generation) sources exist and none is in an error."""
            found = run.source_rows()
            if not set(identities) <= set(found):
                return None
            if any(found[i]["error"] not in (None, *allow) for i in identities):
                return None
            # A deployed environment is being read: `pending` is what the service reports for one that never ran.
            if any(found[i]["state"] == "pending" for i in identities):
                return None
            return found

        def board_is_consistent(snapshot: dict) -> bool:
            """Whatever the scorer has applied adds up: every standing is the sum of its awards' net scores."""
            for standing in snapshot["standings"]:
                net = sum(a["net_score"] for t in snapshot["targets"] if t["team_id"] == standing["team_id"] for a in t.get("awards") or [])
                if net != standing["score"]:
                    return False
            return True

        # ── the reference solver plays all three scenarios of every team, in parallel ─
        with stage("the reference solver solves every environment"):
            def solve(index_team):
                index, team = index_team
                try:
                    return solve_guest_team(team, index, endpoints, stack, admin, flow.campaign_id, work / f"solve-{index}")
                except BaseException:
                    stack.capture_live_evidence(f"team-{team['team_id']}", flow.campaign_id)
                    raise
            with ThreadPoolExecutor(max_workers=len(prepared.teams), thread_name_prefix="team") as pool:
                results = list(pool.map(solve, enumerate(prepared.teams)))
            assert all(result.status == "correct" for result in results), [result.status for result in results]
            run.check_live()
            evidence.passed("reference_solver_three_teams_solve_every_environment")

        flows.detection_and_boards(run, require_alerts=False)
        flows.gateway_restart(run)
        flows.stop_live_monitor(run)
        flows.reset_to_chosen_worker(run, label="failover E2E")
        flows.sla_probe_outage(run)

        # ── a worker's whole stack disappears ─────────────
        active = {row["team_id"]: row for row in run.rows() if row["active"]}
        victim_team = next(index for index, team in enumerate(prepared.teams)
                           if run.current_generation(active[team["team_id"]]["assignment_id"])["worker"] in ("worker-a", "worker-b"))
        victim_id = prepared.teams[victim_team]["team_id"]
        victim = active[victim_id]["assignment_id"]
        old = run.current_generation(victim)
        lost = old["worker"]
        old_flag, _ = read_flag(prepared.teams[victim_team], victim_team, victim, endpoints, stack, admin, flow.campaign_id, work / "old", 40)

        with stage(f"{lost} disappears: the reset waits"):
            outage_start = datetime.now(timezone.utc) - timedelta(seconds=30)
            stack.worker_stack(lost, "stop")
            lost_reset = admin.request("POST", f"/v1/assignments/{victim}/reset", {"reason": "failover E2E: host lost"},
                                       extra_headers={"Idempotency-Key": f"failover-{victim}-lost"})
            time.sleep(60)
            waiting = admin.get(f"/v1/reset-requests/{lost_reset['id']}")
            assert waiting["status"] not in ("succeeded", "failed", "rejected"), waiting
            assert run.current_generation(victim)["generation"] == old["generation"], "the platform must not move on without proof"
            # The detector and both boards stay readable while a host is gone; sources of environments that are
            # still reachable are not disturbed by the one that is not.
            assert isinstance(run.source_rows(), dict) and board_is_consistent(run.b_board())
            still_reachable = [(row["assignment_id"], run.current_generation(row["assignment_id"])["generation"])
                               for tid, row in active.items() if tid != victim_id and run.current_generation(row["assignment_id"])["worker"] != lost]
            assert healthy(still_reachable) is not None, "a lost host must not break the other environments' sources"
            evidence.passed("reset_waits_for_a_lost_worker")

        with stage("the administrator acknowledges the residue and the reset goes on elsewhere"):
            acknowledgement = admin.post(f"/v1/assignments/{victim}/generations/{old['generation']}/residue",
                                         {"reason": f"{lost} is down; failover E2E"})
            assert acknowledgement["acknowledged"] is True and acknowledgement["released"] is False, acknowledgement
            done = admin.wait_reset(admin.get(f"/v1/reset-requests/{lost_reset['id']}"), 900)
            assert done["status"] == "succeeded", done
            new = run.current_generation(victim)
            assert new["generation"] == old["generation"] + 1 and new["worker"] not in (None, lost), (old, new)
            residue = generations(victim)[old["generation"]].get("residue")
            assert residue and not residue.get("resolved_at"), residue
            evidence.data["failover"] = {"lost": lost, "moved_to": new["worker"]}
            evidence.passed("reset_continues_after_acknowledged_residue")
            # The old generation is still unreleased and its peer still registered on the lost worker: the
            # acknowledgement let the reset go on, it did not make the worker safe to retire.
            stack.cordon_worker(lost, run.admin_id)
            assert stack.retire_is_refused(lost, run.admin_id), "an acknowledged but unreleased generation must still block retirement"
            evidence.passed("retirement_refused_while_residue_is_unresolved")

        with stage(f"{lost} comes back and resolves its own residue"):
            stack.worker_stack(lost, "start")
            outage_end = datetime.now(timezone.utc) + timedelta(seconds=30)
            stack.wait_agent_online(lost)
            wait_until("the worker's own evidence resolves the residue",
                       lambda: generations(victim)[old["generation"]].get("residue", {}).get("resolved_at"), timeout=900, interval=10)
            assert stack.topologies(lost, old["topology"]) == [], "nothing of the old generation remains on the recovered worker"
            flag, token = read_flag(prepared.teams[victim_team], victim_team, victim, endpoints, stack, admin, flow.campaign_id, work / "failover", 41)
            assert flag != old_flag
            assert submit(endpoints, token, victim, old_flag)["status"] != "correct", "the old generation's flag is wrong"
            assert submit(endpoints, token, victim, flag)["status"] in ("correct", "already_solved")
            evidence.passed("recovered_worker_resolves_residue_and_new_generation_works")
            wait_until("the detector reads every environment again after the host came back",
                       lambda: healthy([(row["assignment_id"], run.current_generation(row["assignment_id"])["generation"])
                                        for row in run.rows() if row["active"]]), timeout=480, interval=5)
            evidence.passed("detector_recovers_after_the_host_returns")

        with stage("the boards are consistent after the failure"):
            snapshot = wait_until("the B board has applied what the scorer accepted",
                                  lambda: (lambda b: b if b["targets"] and all(t["status"] != "pending" and t["accepted_version"] == t["applied_version"]
                                                                              for t in b["targets"]) else None)(run.b_board()),
                                  timeout=300, interval=5)
            assert board_is_consistent(snapshot), snapshot["standings"]
            assert len(run.a_board()["standings"]) == 3
            evidence.passed("scorer_published_and_boards_consistent")

        flows.keep_evidence(run)
        # The generation that lived on the lost host is read for the record, not asserted: its evidence was on a host
        # that disappeared, and what that promises is not this suite's question (the others must be complete).
        lost_generation = (victim, old["generation"])
        try:
            stream = ExportStream(admin, victim, generation=old["generation"])
            evidence.data["lost_generation_export"] = {"events": sum(1 for _ in stream), "complete": bool(stream.checkpoint["complete"])}
        except Exception as error:  # noqa: BLE001 - recorded
            evidence.data["lost_generation_export"] = f"{type(error).__name__}: {error}"
        flows.archive_and_release(run, exports=run.expected - {lost_generation})
        flows.stop_timeline(run, max_gap=120)

    flows.retire_a_worker(run, lost)
    flows.audit_trail(run, outage=(outage_start.isoformat(timespec="seconds"), outage_end.isoformat(timespec="seconds")))
