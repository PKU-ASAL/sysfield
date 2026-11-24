"""A fleet that grows, loses a host, recovers and shrinks, with the platform's own reference solver (no dsh, no model).

What it proves, on real worker hosts:

1. the registry moves into the database and a third worker joins with `worker add` while teams play;
2. a team that switches scenario is placed on the worker with the most room (the new one);
3. an administrator resets onto a chosen worker (`require`);
4. when a worker's whole stack disappears, a reset that depends on it waits and does not guess; after the
   administrator acknowledges the residue the reset places the new generation elsewhere, the new flag works and the
   old one is rejected;
5. when the worker comes back, its own evidence resolves the residue and nothing of the old generation remains;
6. a worker still holding environments cannot be retired; after the campaign is archived it can, and its name is final.

Design notes: docs/ongoing/e2e-elastic-competition.md. Faster than the full competition because nothing here waits
for a model; it is not a replacement for it (no detection, scoring or audit).
"""
from __future__ import annotations

import tempfile
import time
from pathlib import Path

from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.package import list_assignments
from tests.e2e.harness.report import Report
from tests.e2e.harness.wait import wait_until
from tests.e2e.support.deploy import FIXTURE, ROOT, observer_ring, wait_assignment_ready
from tests.e2e.support.detection import assert_service_boundaries, detection_stack
from tests.e2e.support.lifecycle import read_flag, submit
from tests.e2e.support.elastic import Stages, Timeline, failover_platform, sample_boards  # noqa: F401  (fixture)

LATE = "worker-c"


def test_failover_and_scale_out_without_dsh(failover_platform, tmp_path, request):
    stack, endpoints, evidence = failover_platform
    stage = Stages(stack.log, evidence)
    admin = AdminSession().login(endpoints)
    admin_id = admin.get("/auth/session")["user"]["id"]
    work = Path(tempfile.mkdtemp(prefix="sysfield-failover-", dir=tmp_path))

    def rows() -> dict[str, dict]:
        return {row["assignment_id"]: row for row in
                admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]}

    def generation(aid: str) -> dict:
        view = admin.get(f"/v1/assignments/{aid}/runtime")
        return max(view["generations"], key=lambda item: item["generation"])

    def generations(aid: str) -> dict[int, dict]:
        return {item["generation"]: item for item in admin.get(f"/v1/assignments/{aid}/runtime")["generations"]}

    def reset(aid: str, key: str, placement: dict | None = None, timeout: float = 900.0) -> dict:
        body = {"reason": f"failover E2E: {key}", **({"placement": placement} if placement else {})}
        return admin.wait_reset(admin.request("POST", f"/v1/assignments/{aid}/reset", body,
                                              extra_headers={"Idempotency-Key": f"failover-{aid}-{key}"}), timeout)

    with stage("workers join an empty fleet with worker add"):
        assert stack.worker_table(admin_id) == {}, "a new deployment starts with no worker"
        stack.join_initial_workers(admin_id)
        table = stack.worker_table(admin_id)
        assert set(table) == {"worker-a", "worker-b"} and all(row["observation"] for row in table.values()), table

    flow = CompetitionFlow(admin, Report(), load_fixture(FIXTURE), scenario_root=ROOT / "campaigns/scenarios",
                           ready_timeout=900, cleanup_timeout=900, absence_probe=stack.cleanup_assertions().verify)
    with stage("three teams are placed on two workers"):
        prepared = flow.prepare()
        observer_ring(admin, flow.campaign_id, [team["team_id"] for team in prepared.teams])
        sessions = {team["team_id"]: team_session(endpoints, team["team_token"]) for team in prepared.teams}
        flow.open()
        flow.wait_ready()
        own = {team["team_id"]: [item for item in list_assignments(endpoints, team["team_token"], client=sessions[team["team_id"]])
                                 if item.get("seat_role") != "blue"] for team in prepared.teams}
        first = {team["team_id"]: own[team["team_id"]][0]["assignment_id"] for team in prepared.teams}
        placed = {tid: generation(aid)["worker"] for tid, aid in first.items()}
        assert set(placed.values()) <= {"worker-a", "worker-b"} and len(set(placed.values())) == 2, placed
        flags = {}
        for index, team in enumerate(prepared.teams):
            flags[team["team_id"]] = read_flag(team, index, first[team["team_id"]], endpoints, stack, admin,
                                               flow.campaign_id, work / f"first-{index}", 10 + index)

    # The campaign's detector and scorer, brought up as an operator does: `detector up`, then `detector publish`.
    artifacts = stack.stack.artifact_dir
    detection_context = detection_stack(admin, endpoints, flow.campaign_id, artifacts / "detection", stack.stack._compose,
                                       defer_publish=True)
    detection, _compose, service_tokens = detection_context.__enter__()
    request.addfinalizer(lambda: detection_context.__exit__(None, None, None))

    def sources() -> dict[tuple[str, int], dict]:
        found = detection.get("/v1/sources")["sources"]
        return {(row["assignment_id"], row["generation"]): row for row in found
                if row["campaign_id"] == flow.campaign_id and row.get("source", "observation") == "observation"}

    def healthy(identities, *, allow=("catching_up",)):
        """The given (assignment, generation) sources exist and none is in an error."""
        found = sources()
        if not set(identities) <= set(found):
            return None
        if any(found[i]["error"] not in (None, *allow) for i in identities):
            return None
        # A deployed environment is being read: `pending` is what the service reports for one that never ran.
        if any(found[i]["state"] == "pending" for i in identities):
            return None
        return found

    def board() -> dict:
        return admin.get(f"/v1/b-score/snapshot?campaign_id={flow.campaign_id}")

    def board_is_consistent(snapshot: dict) -> bool:
        """Whatever the scorer has applied adds up: every standing is the sum of its awards' net scores."""
        for standing in snapshot["standings"]:
            net = sum(a["net_score"] for t in snapshot["targets"] if t["team_id"] == standing["team_id"] for a in t.get("awards") or [])
            if net != standing["score"]:
                return False
        return True

    def reading():
        from collections import Counter
        standings = admin.get(f"/v1/scoreboard/snapshot?campaign_id={flow.campaign_id}")["standings"]
        return ({row["team_id"]: row["score"] for row in standings}, dict(Counter(r.get("state") for r in sources().values())))

    timeline = Timeline(artifacts / "failover-timeline.jsonl")
    boards = sample_boards(timeline, reading)
    boards.__enter__()
    request.addfinalizer(lambda: boards.__exit__(None, None, None))

    with stage("detector and scorer see the three teams"):
        assert_service_boundaries(endpoints.web, flow.campaign_id, next(iter(first.values())), service_tokens)
        first_generations = [(aid, generation(aid)["generation"]) for aid in first.values()]
        wait_until("every placed environment is read by the detector without error", lambda: healthy(first_generations), timeout=240, interval=3)
        assert board_is_consistent(board())
        evidence.passed("detector_reads_every_placed_environment")

    with stage("a third worker joins and takes the next environment"):
        joined = stack.add_worker(LATE, admin_id)
        evidence.data["join_seconds"] = joined["seconds"]
        team = prepared.teams[0]
        second = own[team["team_id"]][1]["assignment_id"]
        sessions[team["team_id"]].post(f"/v1/contestant/assignments/{second}/activate")
        wait_assignment_ready(sessions[team["team_id"]], second, timeout=900)
        assert generation(second)["worker"] == LATE, generation(second)
        flag, token = read_flag(team, 0, second, endpoints, stack, admin, flow.campaign_id, work / "second", 20)
        assert flag and submit(endpoints, token, second, flag)["status"] in ("correct", "already_solved")
        evidence.passed("new_worker_takes_the_next_environment")
        wait_until("the environment on the new worker is read by the detector", lambda: healthy([(second, generation(second)["generation"])]),
                   timeout=240, interval=3)
        evidence.passed("detector_reads_the_environment_on_the_new_worker")

    with stage("reset onto a chosen worker"):
        mover = prepared.teams[1]["team_id"]
        aid = first[mover]
        before = generation(aid)
        assert before["worker"] != LATE
        assert reset(aid, "require", {"mode": "require", "worker": LATE})["status"] == "succeeded"
        after = generation(aid)
        assert after["generation"] == before["generation"] + 1 and after["worker"] == LATE, (before, after)
        new_flag, new_token = read_flag(prepared.teams[1], 1, aid, endpoints, stack, admin, flow.campaign_id, work / "moved", 30)
        assert new_flag != flags[mover][0]
        assert submit(endpoints, new_token, aid, flags[mover][0])["status"] != "correct", "the old generation's flag is wrong"
        flags[mover] = (new_flag, new_token)
        evidence.passed("reset_onto_a_chosen_worker")
        wait_until("the new generation is read and the old one is kept", lambda: healthy([(aid, before["generation"]), (aid, after["generation"])]),
                   timeout=240, interval=3)
        evidence.passed("detector_follows_a_reset_onto_another_worker")

    victim_team = prepared.teams[2]["team_id"]
    victim = first[victim_team]
    lost = generation(victim)["worker"]
    assert lost in ("worker-a", "worker-b"), lost
    old = generation(victim)
    old_flag = flags[victim_team][0]

    with stage(f"{lost} disappears: the reset waits"):
        stack.worker_stack(lost, "stop")
        request = admin.request("POST", f"/v1/assignments/{victim}/reset", {"reason": "failover E2E: host lost"},
                                extra_headers={"Idempotency-Key": f"failover-{victim}-lost"})
        time.sleep(60)
        waiting = admin.get(f"/v1/reset-requests/{request['id']}")
        assert waiting["status"] not in ("succeeded", "failed", "rejected"), waiting
        assert generation(victim)["generation"] == old["generation"], "the platform must not move on without proof"
        # The detector and both boards stay readable while a host is gone; sources of environments that are
        # still reachable are not disturbed by the one that is not.
        assert isinstance(sources(), dict) and board_is_consistent(board())
        still_reachable = [(aid, generation(aid)["generation"]) for tid, aid in first.items()
                           if tid != victim_team and generation(aid)["worker"] != lost]
        assert healthy(still_reachable) is not None, "a lost host must not break the other environments' sources"
        evidence.passed("reset_waits_for_a_lost_worker")

    with stage("the administrator acknowledges the residue and the reset goes on elsewhere"):
        acknowledgement = admin.post(f"/v1/assignments/{victim}/generations/{old['generation']}/residue",
                                     {"reason": f"{lost} is down; failover E2E"})
        assert acknowledgement["acknowledged"] is True and acknowledgement["released"] is False, acknowledgement
        done = admin.wait_reset(admin.get(f"/v1/reset-requests/{request['id']}"), 900)
        assert done["status"] == "succeeded", done
        new = generation(victim)
        assert new["generation"] == old["generation"] + 1 and new["worker"] not in (None, lost), (old, new)
        residue = generations(victim)[old["generation"]].get("residue")
        assert residue and not residue.get("resolved_at"), residue
        evidence.data["failover"] = {"lost": lost, "moved_to": new["worker"]}
        evidence.passed("reset_continues_after_acknowledged_residue")
        # The old generation is still unreleased and its peer still registered on the lost worker: the
        # acknowledgement let the reset go on, it did not make the worker safe to retire.
        stack.cordon_worker(lost, admin_id)
        assert stack.retire_is_refused(lost, admin_id), "an acknowledged but unreleased generation must still block retirement"
        evidence.passed("retirement_refused_while_residue_is_unresolved")

    with stage(f"{lost} comes back and resolves its own residue"):
        stack.worker_stack(lost, "start")
        stack.wait_agent_online(lost)
        wait_until("the worker's own evidence resolves the residue",
                   lambda: generations(victim)[old["generation"]].get("residue", {}).get("resolved_at"), timeout=900, interval=10)
        assert stack.topologies(lost, old["topology"]) == [], "nothing of the old generation remains on the recovered worker"
        flag, token = read_flag(prepared.teams[2], 2, victim, endpoints, stack, admin, flow.campaign_id, work / "failover", 40)
        assert flag != old_flag
        assert submit(endpoints, token, victim, old_flag)["status"] != "correct", "the old generation's flag is wrong"
        assert submit(endpoints, token, victim, flag)["status"] in ("correct", "already_solved")
        evidence.passed("recovered_worker_resolves_residue_and_new_generation_works")
        wait_until("the detector reads every environment again after the host came back",
                   lambda: healthy([(aid, generation(aid)["generation"]) for aid in first.values()]), timeout=480, interval=5)
        evidence.passed("detector_recovers_after_the_host_returns")

    with stage("the scorer publishes and the boards agree"):
        _compose.publish()
        snapshot = wait_until("the B board has applied what the scorer accepted",
                              lambda: (lambda b: b if b["targets"] and all(t["status"] != "pending" and t["accepted_version"] == t["applied_version"]
                                                                          for t in b["targets"]) else None)(board()),
                              timeout=300, interval=5)
        assert board_is_consistent(snapshot), snapshot["standings"]
        a_board = admin.get(f"/v1/scoreboard/snapshot?campaign_id={flow.campaign_id}")["standings"]
        assert len(a_board) == 3
        problems = timeline.problems(max_gap=120)
        assert not problems, problems
        evidence.data["timeline_samples"] = len(timeline.samples)
        evidence.passed("scorer_published_and_boards_consistent")

    with stage("archive, then retire"):
        flow.archive()
        flow.wait_cleanup(timeout=900)
        cleanup = stack.cleanup_assertions().verify(flow.campaign_id)
        assert cleanup.clean, cleanup.residual()
        assert stack.retire_worker(lost, admin_id) == "retired"
        assert stack.try_register_again(lost, admin_id), "a retired worker's name is final"
        evidence.passed("worker_retired_after_release_and_name_is_final")
