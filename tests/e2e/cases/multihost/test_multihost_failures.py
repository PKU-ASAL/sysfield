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

from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CampaignFixture, CompetitionFlow, Team
from tests.e2e.harness.multihost import SYSBOX_PORT
from tests.e2e.harness.report import Report
from tests.e2e.harness.wait import wait_until
from tests.e2e.support.multihost import ROOT, SCENARIO, platform  # noqa: F401 - the lab fixture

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
    current = next(row for row in admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"] if row["team_id"] == release_team)
    assert current["generation"] == 1 and current["outcome"] == "ready"

    flow.archive()
    flow.wait_cleanup(timeout=300.0)
    result = cleanup.verify(flow.campaign_id)
    assert result.clean, result.residual()
    for guest in guests.values():
        assert guest.text("docker network ls --filter name=sysbox- -q | wc -l") == "0"
