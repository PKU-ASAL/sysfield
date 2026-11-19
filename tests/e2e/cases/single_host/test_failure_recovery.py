"""The field incidents, reproduced on a real stack and driven to recovery.

Each test arranges the failure that stopped a real environment, on this
test's own isolated Compose stack and against objects it alone creates, and
then requires what a contestant and an administrator need: the environment is
ready again, the old generation is released on the worker, and the runtime
view explains what happened. Foreign Docker objects the tests create carry a
label with the stack's project name and are removed by that label alone.
"""
from __future__ import annotations

from dataclasses import replace
import json
import os
from pathlib import Path
import re
import signal
import subprocess

import pytest

from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import ROOT, Stack
from tests.e2e.harness.wait import wait_until

FIXTURE = Path(__file__).resolve().parents[2] / "fixtures" / "campaign-offensive.yaml"
FOREIGN_LABEL = "sysfield.e2e.foreign"
pytestmark = pytest.mark.skipif(not os.environ.get("SYSBOX_IMAGE"), reason="requires explicit verified SYSBOX_IMAGE")


def docker(*args, check=True):
    return subprocess.run(["docker", *args], check=check, capture_output=True, text=True, timeout=60)


def node_container_name(topology):
    """The name Sysbox gives the scenario's only node (runtime/names.go)."""
    return f"sysbox-lab-{topology}-node-web"


def nat_network_name(topology):
    """The Docker network behind the scenario's NAT network (docker/managed_bridge.go)."""
    return f"sysbox-nat-lab-{topology}-net-lab"


def topology_objects(topology):
    """Containers and networks Sysbox labelled with this topology, running or not."""
    containers = docker("ps", "-a", "-q", "--filter", f"label=sysbox.topology={topology}").stdout.split()
    networks = docker("network", "ls", "-q", "--filter", f"label=sysbox.topology={topology}").stdout.split()
    return containers, networks


def running_node(topology):
    ids = docker("ps", "-q", "--filter", f"label=sysbox.topology={topology}", "--filter", "status=running").stdout.split()
    return ids[0] if ids else None


class Foreign:
    """Docker objects a test creates to stand in the way of Sysbox."""

    def __init__(self, project):
        assert re.fullmatch(r"sysfield-e2e-[0-9a-f]{10}", project), "not an isolated E2E stack"
        self.project = project

    def container(self, name, *extra):
        docker("run", "-d", "--name", name, "--label", f"{FOREIGN_LABEL}={self.project}", *extra, "alpine:3.22", "sleep", "infinity")

    def remove_all(self):
        ids = docker("ps", "-a", "-q", "--filter", f"label={FOREIGN_LABEL}={self.project}", check=False).stdout.split()
        for cid in ids:
            docker("rm", "-f", cid, check=False)


def owned_service(stack, service):
    ids = stack._compose("ps", "-q", service, capture_output=True).stdout.split()
    assert len(ids) == 1, f"{service} identity is ambiguous"
    labels = json.loads(docker("inspect", ids[0]).stdout)[0]["Config"]["Labels"]
    assert labels.get("com.docker.compose.project") == stack.project, "service ownership mismatch"
    assert labels.get("com.docker.compose.service") == service, "service ownership mismatch"
    return ids[0]


def red_assignment(admin, flow, prepared):
    rows = admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]
    return next(row for row in rows if row["team_id"] == prepared.teams[0]["team_id"])


def generation_view(admin, assignment_id, generation):
    view = admin.get(f"/v1/assignments/{assignment_id}/runtime")
    return next(row for row in view["generations"] if row["generation"] == generation)


def released(admin, assignment_id, generation, intent):
    """True once the generation's release settled and nothing of it is on the host."""
    row = generation_view(admin, assignment_id, generation)
    op = row["operation"] or {}
    if row["diagnosis"] != "settled" or op.get("intent") != intent or op.get("status") != "succeeded":
        return False
    containers, networks = topology_objects(row["topology"])
    assert not containers and not networks, f"generation {generation} settled with objects left: {containers + networks}"
    return row


def start_campaign(stack, endpoints, campaign_id):
    admin = AdminSession().login(endpoints)
    fixture = replace(load_fixture(FIXTURE), campaign_id=campaign_id, activate_teams=("team-red",))
    flow = CompetitionFlow(admin, Report(), fixture, scenario_root=ROOT / "campaigns/scenarios", ready_timeout=900, absence_probe=CleanupAssertions.for_stack(stack).verify)
    return admin, flow, flow.prepare()


def finish_campaign(stack, flow):
    flow.archive()
    flow.wait_cleanup()
    assert CleanupAssertions.for_stack(stack).verify(flow.campaign_id).clean


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    stack = Stack.create(tmp_path_factory.mktemp("e2e-failure-recovery"))
    try:
        yield stack, stack.start()
    finally:
        try:
            stack.capture_diagnostics()
        finally:
            stack.stop()


@pytest.fixture
def campaign(platform, request):
    stack, endpoints = platform
    foreign = Foreign(stack.project)
    words = request.node.name.split("_")
    admin, flow, prepared = start_campaign(stack, endpoints, "e2e-" + "-".join(words[1:4]))
    try:
        yield stack, endpoints, admin, flow, prepared, foreign
    finally:
        foreign.remove_all()
        flow.best_effort_cleanup()


# The production incident, seen from the control plane. The first Apply of an
# environment failed after its network was created. The control plane must not
# wait for that run or leave its remains: it rebuilds, and the failed
# generation is released on the worker.
def test_failed_first_apply_is_rebuilt_and_its_generation_released(campaign):
    stack, endpoints, admin, flow, prepared, foreign = campaign
    before = red_assignment(admin, flow, prepared)
    assert before["generation"] == 0
    # Sysbox refuses to replace a container of its node's name that it does
    # not own, so the node create fails after the network create succeeded.
    foreign.container(node_container_name(before["topology_name"]))

    flow.open()
    rows = flow.wait_ready()
    ready = next(row for row in rows if row["assignment_id"] == before["assignment_id"])
    assert ready["generation"] == 1, "the failed first generation was not rebuilt"
    assert ready["topology_name"] != before["topology_name"]
    assert running_node(ready["topology_name"])

    old = wait_until("failed generation released", lambda: released(admin, before["assignment_id"], 0, "rebuild"), timeout=300)
    assert old["topology"] == before["topology_name"]
    assert generation_view(admin, before["assignment_id"], 1)["diagnosis"] == "settled"
    finish_campaign(stack, flow)


# The manual incident. The host supervisor was killed while an Apply was in
# the middle of its work. The restarted supervisor must close that run so the
# control plane can rebuild, and the interrupted generation must be released.
def test_host_supervisor_killed_during_apply_still_yields_a_ready_environment(campaign):
    stack, endpoints, admin, flow, prepared, foreign = campaign
    before = red_assignment(admin, flow, prepared)
    flow.open()
    wait_until("first generation node running", lambda: running_node(before["topology_name"]), timeout=600)

    supervisor = owned_service(stack, "sysbox-host")
    def state():
        return json.loads(docker("inspect", supervisor).stdout)[0]["State"]
    before_kill = state()
    assert before_kill["Running"] and before_kill["Pid"] > 0
    # The process dies as it did in the incident. `docker kill` would count as
    # a manual stop and keep the restart policy from bringing it back.
    os.kill(before_kill["Pid"], signal.SIGKILL)
    wait_until("host supervisor restarted", lambda: state()["Running"] and state()["StartedAt"] != before_kill["StartedAt"], timeout=120)

    rows = flow.wait_ready()
    ready = next(row for row in rows if row["assignment_id"] == before["assignment_id"])
    assert ready["generation"] >= 1, "the interrupted first generation was not rebuilt"
    assert running_node(ready["topology_name"])
    for generation in range(ready["generation"]):
        wait_until(f"generation {generation} released", lambda: released(admin, before["assignment_id"], generation, "rebuild"), timeout=300)
    finish_campaign(stack, flow)


# The journal incident. During a reset, the release of the old generation
# failed on the worker, and the control plane recorded the failure and never
# tried again. The reset now completes once the obstacle is gone.
def test_reset_completes_after_the_old_generation_release_fails_once(campaign):
    stack, endpoints, admin, flow, prepared, foreign = campaign
    flow.open()
    rows = flow.wait_ready()
    row = next(row for row in rows if row["team_id"] == prepared.teams[0]["team_id"])
    assignment, old_topology = row["assignment_id"], row["topology_name"]
    # A foreign endpoint keeps Docker from removing the NAT network, so the
    # Destroy fails after the node is gone.
    foreign.container(f"e2e-endpoint-{old_topology[-16:]}", "--network", nat_network_name(old_topology))

    red = team_session(endpoints, prepared.teams[0]["team_token"])
    request = red.submit_reset(assignment)

    def release_failed():
        op = generation_view(admin, assignment, 0)["operation"] or {}
        return op if op.get("intent") == "suspend" and op.get("status") == "failed" else None
    failed = wait_until("old generation release failed on the worker", release_failed, timeout=300)
    assert generation_view(admin, assignment, 0)["diagnosis"] == "retrying_cleanup"
    assert red.get(f"/v1/reset-requests/{request['id']}")["status"] == "running"

    foreign.remove_all()
    result = red.wait_reset(request, timeout=900)
    assert result["status"] == "succeeded"
    old = released(admin, assignment, 0, "suspend")
    assert old and old["operation"]["retries"] >= 1, f"release did not retry: {old}"
    current = red_assignment(admin, flow, prepared)
    assert current["generation"] == 1 and current["outcome"] == "ready"
    assert running_node(current["topology_name"])
    finish_campaign(stack, flow)
