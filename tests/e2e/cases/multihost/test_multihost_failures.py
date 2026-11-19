"""Failures on real workers — the ``e2e-multihost-failures`` suite.

Same layout as ``e2e-multihost``: the control plane on this host, every
execution host a Firecracker guest with its own Sysbox. Each test arranges a
failure on a worker, with Docker objects it creates and labels itself inside
that guest, and requires the control plane to recover through the worker that
holds the environment:

- the first Apply of an environment fails on its worker; the environment is
  rebuilt and the failed generation is released on the worker recorded for it;
- the release of a generation keeps failing on its worker until an operator
  destroys the topology there; the control plane then moves on by itself.
"""
from __future__ import annotations

import json
import secrets
import time
import urllib.request

import pytest

from tests.e2e.harness.api import APIError
from tests.e2e.harness.assignments import wait_ready
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CampaignFixture, CompetitionFlow, Team
from tests.e2e.harness.multihost import SYSBOX_PORT
from tests.e2e.harness.package import list_assignments
from tests.e2e.harness.report import Report
from tests.e2e.harness.wait import wait_until
from tests.e2e.support.multihost import ROOT, SCENARIO, platform  # noqa: F401 - the lab fixture

SECOND_SCENARIO = "test-L2-struts2-records"

FOREIGN_LABEL = "sysfield.e2e.foreign"


def labelled(guest, kind: str, topology: str) -> list[str]:
    """Docker objects of one kind that Sysbox labelled with this topology."""
    listing = {"container": "docker ps -a -q", "network": "docker network ls -q"}[kind]
    return guest.text(f"{listing} --filter label=sysbox.topology={topology}").split()


def foreign(guest, image: str, name: str, *options: str) -> None:
    """A container this suite owns that stands in Sysbox's way inside the guest."""
    guest.run(f"docker run -d --name {name} --label {FOREIGN_LABEL}=1 --entrypoint sleep {' '.join(options)} {image} infinity")


def remove_foreign(guest) -> None:
    guest.run(f"docker ps -a -q --filter label={FOREIGN_LABEL}=1 | xargs -r docker rm -f", check=False)


def generation_view(admin, assignment_id: str, generation: int) -> dict:
    view = admin.get(f"/v1/assignments/{assignment_id}/runtime")
    return next(row for row in view["generations"] if row["generation"] == generation)


def settled(admin, assignment_id: str, generation: int, intent: str):
    row = generation_view(admin, assignment_id, generation)
    op = row["operation"] or {}
    return row if row["diagnosis"] == "settled" and op.get("intent") == intent and op.get("status") == "succeeded" else None


def emergency_destroy(stack, worker, topology: str) -> None:
    """What an operator does on the worker: destroy the topology with that host's own Sysbox."""
    request = urllib.request.Request(
        f"http://{worker.address}:{SYSBOX_PORT}/v1/topologies/{topology}/destroy", method="POST", data=b"",
        headers={"Authorization": "Bearer " + stack._workers[worker.name].sysbox_token,
                 "Idempotency-Key": "e2e-emergency-" + secrets.token_hex(8)})
    with urllib.request.urlopen(request, timeout=30) as response:
        run_id = json.load(response)["run_id"]

    def finished():
        run = stack.sysbox(worker.name, f"/v1/runs/{run_id}")
        assert run["status"] != "failed", f"the emergency Destroy failed: {run.get('error')}"
        return run if run["status"] == "done" else None
    wait_until("emergency Destroy on the worker", finished, timeout=180, interval=2)


def test_failures_on_workers_are_recovered_through_the_worker_that_holds_them(platform, request) -> None:
    stack, endpoints, _ = platform
    workers = {worker.name: worker for worker in stack.lab.config.workers}
    guests = stack.lab.guests
    image = stack.lab.config.preload_images[0]  # the guests have no route to a registry
    fixture = CampaignFixture(campaign_id="mh-fail", name="Multi-host failure recovery",
                              teams=[Team("team-apply", "Apply fails"), Team("team-release", "Release fails")],
                              scenarios=[SCENARIO], reset_max=1)
    admin = AdminSession().login(endpoints)
    cleanup = stack.cleanup_assertions()
    flow = CompetitionFlow(admin, Report(), fixture, scenario_root=ROOT / "campaigns/scenarios",
                           ready_timeout=900.0, absence_probe=cleanup.verify)
    request.addfinalizer(flow.best_effort_cleanup)
    for guest in guests.values():
        request.addfinalizer(lambda guest=guest: remove_foreign(guest))
    prepared = flow.prepare()
    rows = {row["team_id"]: row for row in admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]}
    apply_team, release_team = (team["team_id"] for team in prepared.teams)

    # ── The first Apply fails on whichever worker the environment is placed on ──
    # Sysbox refuses to replace a container of its node's name that it does not
    # own, so the node create fails after the network create succeeded. Where
    # the environment will be placed is not known yet: block the name everywhere.
    failed_topology = rows[apply_team]["topology_name"]
    assert rows[apply_team]["generation"] == 0
    for guest in guests.values():
        foreign(guest, image, f"sysbox-lab-{failed_topology}-node-web")

    flow.open()
    flow.wait_ready()
    rebuilt = next(row for row in admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"] if row["team_id"] == apply_team)
    assert rebuilt["generation"] == 1 and rebuilt["topology_name"] != failed_topology, "the failed first generation was not rebuilt"
    assert labelled(guests[stack.placement(rebuilt["topology_name"])], "container", rebuilt["topology_name"])

    old = wait_until("failed generation released", lambda: settled(admin, rebuilt["assignment_id"], 0, "rebuild"), timeout=300, interval=2)
    # The release went to the worker recorded for the failed generation, and it
    # removed what Sysbox owned there without touching the container it did not.
    assert old["worker"] in workers, old
    holder = guests[old["worker"]]
    assert not labelled(holder, "container", failed_topology) and not labelled(holder, "network", failed_topology)
    assert not stack.topologies(old["worker"], failed_topology)
    assert holder.text(f"docker ps -q --filter name=^sysbox-lab-{failed_topology}-node-web$"), "Destroy removed a container it does not own"
    for guest in guests.values():
        remove_foreign(guest)

    # ── A release keeps failing on its worker until an operator destroys the topology there ──
    stuck = next(row for row in admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"] if row["team_id"] == release_team)
    assert stuck["generation"] == 0
    worker = workers[stack.placement(stuck["topology_name"])]
    guest = guests[worker.name]
    # A foreign endpoint keeps Docker from removing the NAT network, so every
    # Destroy the control plane submits fails after the node is gone.
    foreign(guest, image, "e2e-endpoint", "--network", f"sysbox-nat-lab-{stuck['topology_name']}-net-lab")
    contestant = team_session(endpoints, next(team["team_token"] for team in prepared.teams if team["team_id"] == release_team))
    reset = contestant.submit_reset(stuck["assignment_id"])

    def retried_and_failed_again():
        row = generation_view(admin, stuck["assignment_id"], 0)
        op = row["operation"] or {}
        return row if op.get("intent") == "suspend" and op.get("status") == "failed" and op.get("retries", 0) >= 1 else None
    # After its first retry has failed too, the next one is at least a minute away.
    failing = wait_until("release failed again after a retry", retried_and_failed_again, timeout=420, interval=1)
    assert failing["worker"] == worker.name and failing["diagnosis"] == "retrying_cleanup", failing
    assert contestant.get(f"/v1/reset-requests/{reset['id']}")["status"] == "running"
    runtime = admin.get(f"/v1/assignments/{stuck['assignment_id']}/runtime")
    assert runtime["reset"]["id"] == reset["id"]
    assert runtime["reset"]["status"] == "running"
    assert runtime["reset"]["old_generation"] == stuck["generation"]
    retries = failing["operation"]["retries"]

    remove_foreign(guest)
    emergency_destroy(stack, worker, stuck["topology_name"])
    started = time.monotonic()
    released = wait_until("control plane notices the released topology", lambda: settled(admin, stuck["assignment_id"], 0, "suspend"), timeout=120, interval=1)
    # The failed row itself was settled from the worker's receipt: no further attempt was submitted.
    assert released["operation"]["retries"] == retries, f"the control plane retried instead of noticing: {released}"
    assert time.monotonic() - started < 50, "noticed only when the next retry was due"
    assert not labelled(guest, "container", stuck["topology_name"]) and not labelled(guest, "network", stuck["topology_name"])
    assert contestant.wait_reset(reset, timeout=900)["status"] == "succeeded"
    runtime = admin.get(f"/v1/assignments/{stuck['assignment_id']}/runtime")
    assert runtime["reset"]["status"] == "succeeded"
    assert runtime["reset"]["new_generation"] == 1
    current = next(row for row in admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"] if row["team_id"] == release_team)
    assert current["generation"] == 1 and current["outcome"] == "ready"

    flow.archive()
    flow.wait_cleanup(timeout=300.0)
    result = cleanup.verify(flow.campaign_id)
    assert result.clean, result.residual()
    for guest in guests.values():
        assert guest.text("docker network ls --filter name=sysbox- -q | wc -l") == "0"


def test_switch_back_cannot_reset_while_previous_cleanup_is_pending(platform, request) -> None:
    stack, endpoints, _ = platform
    image = stack.lab.config.preload_images[0]
    fixture = CampaignFixture(
        campaign_id="mh-suspend-gate",
        name="Switch back during pending teardown",
        teams=[Team("team-switch", "Switch")],
        scenarios=[SCENARIO, SECOND_SCENARIO],
        reset_max=1,
    )
    admin = AdminSession().login(endpoints)
    cleanup = stack.cleanup_assertions()
    flow = CompetitionFlow(admin, Report(), fixture, scenario_root=ROOT / "campaigns/scenarios",
                           ready_timeout=900.0, absence_probe=cleanup.verify)
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()
    team = prepared.teams[0]
    flow.open()
    flow.wait_ready()
    client = team_session(endpoints, team["team_token"])
    own = list_assignments(endpoints, team["team_token"], client=client)
    assert [row["ordinal"] for row in own] == [0, 1]
    first, second = own

    if not first.get("active"):
        client.post(f"/v1/contestant/assignments/{first['assignment_id']}/activate")
        wait_ready(client, first["assignment_id"], timeout=900)
    def rows():
        return {row["assignment_id"]: row for row in
                admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]}

    old = rows()[first["assignment_id"]]
    topology = old["topology_name"]
    worker_name = stack.placement(topology)
    guest = stack.lab.guests[worker_name]
    worker = next(item for item in stack.lab.config.workers if item.name == worker_name)
    request.addfinalizer(lambda: remove_foreign(guest))

    # A foreign endpoint keeps the old NAT network alive, so the switch's
    # suspend/Destroy fails after the node is gone.
    foreign(guest, image, f"e2e-switch-{secrets.token_hex(4)}",
            "--network", f"sysbox-nat-lab-{topology}-net-lab")
    client.post(f"/v1/contestant/assignments/{second['assignment_id']}/activate")
    wait_ready(client, second["assignment_id"], timeout=900)

    def suspend_failed():
        row = rows()[first["assignment_id"]]
        view = generation_view(admin, first["assignment_id"], old["generation"])
        op = view["operation"] or {}
        return view if row.get("suspend_pending") and not row.get("active") \
            and op.get("intent") == "suspend" and op.get("status") == "failed" else None

    failed = wait_until("switch teardown to fail", suspend_failed, timeout=420, interval=2)
    assert failed["diagnosis"] == "retrying_cleanup", failed

    # Switch back while the old teardown is still failing. Activation is
    # intentionally queued, but reset must not be admitted into a request that
    # can only wait on the failed suspend.
    client.post(f"/v1/contestant/assignments/{first['assignment_id']}/activate")

    def reactivated():
        row = rows()[first["assignment_id"]]
        return row if row.get("active") and row.get("suspend_pending") else None

    wait_until("switch back retains pending teardown", reactivated, timeout=60, interval=1)
    with pytest.raises(APIError) as denied:
        client.submit_reset(first["assignment_id"], reason="reset while old teardown is pending")
    assert denied.value.status == 409, denied.value
    assert "reset_suspending" in denied.value.body or "正在停止" in denied.value.body, denied.value.body

    # Once the operator removes the obstacle and destroys the stranded
    # topology on its worker, the controller settles the old suspend from the
    # receipt and reset can proceed normally.
    remove_foreign(guest)
    emergency_destroy(stack, worker, topology)
    try:
        wait_until("old suspend settles", lambda: not rows()[first["assignment_id"]].get("suspend_pending"),
                   timeout=120, interval=2)
    except AssertionError:
        print(json.dumps({
            "assignment": rows()[first["assignment_id"]],
            "runtime": generation_view(admin, first["assignment_id"], old["generation"]),
        }, ensure_ascii=False, indent=2))
        raise
    wait_ready(client, first["assignment_id"], timeout=900)
    reset = client.submit_reset(first["assignment_id"], reason="after cleanup")
    assert client.wait_reset(reset, timeout=900)["status"] == "succeeded"
    current = rows()[first["assignment_id"]]
    assert current["generation"] == old["generation"] + 1
    assert current["outcome"] == "ready"

    flow.archive()
    flow.wait_cleanup(timeout=300.0)
    assert cleanup.verify(flow.campaign_id).clean


def test_abandoned_reset_quarantines_generation_and_unblocks_other_assignments(platform, request) -> None:
    stack, endpoints, _ = platform
    image = stack.lab.config.preload_images[0]
    fixture = CampaignFixture(
        campaign_id="mh-abandon-reset",
        name="Abandon a stranded reset",
        teams=[Team("team-abandon", "Abandon")],
        scenarios=[SCENARIO, SECOND_SCENARIO],
        reset_max=1,
    )
    admin = AdminSession().login(endpoints)
    cleanup = stack.cleanup_assertions()
    flow = CompetitionFlow(admin, Report(), fixture, scenario_root=ROOT / "campaigns/scenarios",
                           ready_timeout=900.0, absence_probe=cleanup.verify)
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()
    team = prepared.teams[0]
    flow.open()
    flow.wait_ready()
    client = team_session(endpoints, team["team_token"])
    own = list_assignments(endpoints, team["team_token"], client=client)
    assert [row["ordinal"] for row in own] == [0, 1]
    first, second = own

    if not first.get("active"):
        client.post(f"/v1/contestant/assignments/{first['assignment_id']}/activate")
        wait_ready(client, first["assignment_id"], timeout=900)

    def rows():
        return {row["assignment_id"]: row for row in
                admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]}

    old = rows()[first["assignment_id"]]
    topology = old["topology_name"]
    worker_name = stack.placement(topology)
    guest = stack.lab.guests[worker_name]
    worker = next(item for item in stack.lab.config.workers if item.name == worker_name)
    request.addfinalizer(lambda: remove_foreign(guest))

    # Make the reset's old-generation Destroy fail on the worker.
    foreign(guest, image, f"e2e-abandon-{secrets.token_hex(4)}",
            "--network", f"sysbox-nat-lab-{topology}-net-lab")
    reset = client.submit_reset(first["assignment_id"], reason="stranded reset")

    def release_failed():
        view = generation_view(admin, first["assignment_id"], old["generation"])
        op = view["operation"] or {}
        return view if op.get("intent") == "suspend" and op.get("status") == "failed" else None

    failed = wait_until("reset cleanup to fail", release_failed, timeout=420, interval=2)
    assert failed["diagnosis"] == "retrying_cleanup", failed

    # PR3: the running reset blocks only its own assignment, not the team's
    # other scenario. Before PR3 this activation was rejected team-wide.
    client.post(f"/v1/contestant/assignments/{second['assignment_id']}/activate")
    wait_ready(client, second["assignment_id"], timeout=900)

    abandoned = admin.post(f"/v1/reset-requests/{reset['id']}/abandon",
                           {"reason": "operator stops waiting for stranded cleanup"})
    assert abandoned["status"] == "abandoned", abandoned
    runtime = admin.get(f"/v1/assignments/{first['assignment_id']}/runtime")
    assert runtime["reset"]["status"] == "abandoned"
    assert runtime["reset"]["abandon_reason"] == "operator stops waiting for stranded cleanup"
    stranded = rows()[first["assignment_id"]]
    assert stranded["active"] is False and stranded["suspend_pending"] is True, stranded

    # The old generation is quarantined: it cannot be activated, and the team
    # cannot submit another reset until its cleanup is proven.
    with pytest.raises(APIError) as quarantined:
        client.post(f"/v1/contestant/assignments/{first['assignment_id']}/activate")
    assert quarantined.value.status == 409, quarantined.value

    remove_foreign(guest)
    emergency_destroy(stack, worker, topology)
    wait_until("quarantined generation release", lambda: not rows()[first["assignment_id"]].get("suspend_pending"),
               timeout=180, interval=2)
    wait_ready(client, second["assignment_id"], timeout=900)

    # Cleanup proof clears the quarantine; the old assignment can be used again.
    client.post(f"/v1/contestant/assignments/{first['assignment_id']}/activate")
    wait_ready(client, first["assignment_id"], timeout=900)
    assert rows()[first["assignment_id"]]["generation"] == old["generation"]

    # The normal recovery path is not only "can activate": once the quarantine
    # is cleared, an explicit reset must cut over to generation+1 and ready.
    # Use the administrator request because the abandoned attempt consumed the
    # contestant's reset quota and the administrator path bypasses that quota.
    recovered = admin.submit_reset(first["assignment_id"], reason="after quarantine cleared")
    assert admin.wait_reset(recovered, timeout=900)["status"] == "succeeded"
    current = rows()[first["assignment_id"]]
    assert current["generation"] == old["generation"] + 1, current
    assert current["outcome"] == "ready", current

    flow.archive()
    flow.wait_cleanup(timeout=300.0)
    assert cleanup.verify(flow.campaign_id).clean
