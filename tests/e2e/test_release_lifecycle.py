"""Release/reset acceptance using harmless test-owned Alpine containers.

Run serially on an idle isolated host with an explicitly verified SYSBOX_IMAGE
and E2E_RECONCILE_WORKERS >= 2. No contestant solver, flag, or exploit is used.
The shared Stack fixture owns every service; diagnostics precede teardown.
"""

from pathlib import Path

import pytest

from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CampaignFixture, CompetitionFlow, Team
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack


TOPOLOGY = '''substrate "docker" {
  alias = "local"
}
variable "team_index" {
  type = number
}
resource "sysbox_network" "lab" {
  cidr = cidrsubnet("10.204.0.0/14", 10, var.team_index)
  nat = true
}
resource "sysbox_image" "base" {
  substrate    = substrate.docker.local
  kind         = "oci"
  source       = "alpine:3.20"
  architecture = "amd64"
  guest_family = "linux"
}
resource "sysbox_node" "web" {
  substrate = substrate.docker.local
  image = sysbox_image.base.id
  vcpus = 1
  memory = "128"
  provider "docker" {
    entrypoint = ["/bin/sleep"]
    command = ["86400"]
  }
  link "lab" {
    network = sysbox_network.lab.id
    ip = "${cidrhost(cidrsubnet("10.204.0.0/14", 10, var.team_index), 10)}/24"
  }
}
check "running" {
  data "sysbox_exec" "probe" {
    node = sysbox_node.web.id
    argv = ["/bin/true"]
  }
  assert {
    condition = data.sysbox_exec.probe.exit_code == 0
    error_message = "lifecycle fixture is not ready"
  }
}
'''


def write_scenarios(root: Path) -> list[str]:
    names = [f"lifecycle-{number}" for number in range(3)]
    for name in names:
        directory = root / name
        (directory / "sysbox").mkdir(parents=True)
        (directory / "sysbox/field.sysbox.hcl").write_text(TOPOLOGY)
        (directory / "metadata.yaml").write_text(
            f"name: {name}\n"
            "description: Harmless lifecycle acceptance container\n"
            "task_low: Verify the managed environment lifecycle\n"
            "contestant_view: full\n"
            "contestant_observation: admin-only\n"
            "substrate: docker\n"
        )
        (directory / "canary.yaml").write_text("canary:\n  flags: []\n")
    return names


def assignment_ready(row: dict, *, generation: int | None = None):
    assert row.get("outcome") != "failed", f"assignment {row['assignment_id']} failed"
    if generation is not None and row.get("generation") != generation:
        return None
    if (row.get("active") and not row.get("suspend_pending")
            and row.get("phase") == "ready" and row.get("outcome") == "ready"):
        return row
    return None


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    stack = Stack.create(tmp_path_factory.mktemp("e2e-release-lifecycle"))
    assert stack.reconcile_workers >= 2, "lifecycle acceptance requires at least two workers"
    try:
        yield stack, stack.start()
    finally:
        try:
            stack.capture_diagnostics()
        finally:
            stack.stop()


@pytest.fixture
def campaign(platform, request, tmp_path):
    stack, endpoints = platform
    admin = AdminSession().login(endpoints)
    cleanup = CleanupAssertions.for_stack(stack)
    fixture = CampaignFixture(
        campaign_id="e2e-release",
        name="Release lifecycle acceptance",
        teams=[Team("team-a", "Lifecycle A")],
        scenarios=write_scenarios(tmp_path),
        reset_max=3,
    )
    flow = CompetitionFlow(
        admin, Report(), fixture, scenario_root=tmp_path,
        absence_probe=cleanup.verify,
    )
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()
    flow.open()
    flow.wait_ready()
    team = prepared.teams[0]["team_id"]
    token = admin.post(f"/v1/campaigns/{flow.campaign_id}/teams/{team}/join-token")["token"]
    return flow, team_session(endpoints, token), cleanup


def assignment_rows(flow):
    return flow.client.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]


def wait_assignment(flow, assignment_id, predicate):
    def observed():
        row = next(row for row in assignment_rows(flow) if row["assignment_id"] == assignment_id)
        return bool(predicate(row)), row

    return flow._poll(f"assignment {assignment_id} lifecycle", observed, flow.ready_timeout)


def archive_and_verify(flow, cleanup):
    flow.archive()
    flow.wait_cleanup()
    result = cleanup.verify(flow.campaign_id)
    assert result.clean, result.residual()


def test_archive_includes_assignments_that_were_never_created(campaign):
    flow, _, cleanup = campaign
    rows = assignment_rows(flow)
    assert len(rows) == 3
    never_created = [row for row in rows if not row.get("active")]
    assert len(never_created) == 2
    assert all(row.get("outcome") is None and row.get("phase") in {"queued", "gone"} for row in never_created)
    archive_and_verify(flow, cleanup)


def test_switch_release_reset_and_archive(campaign):
    flow, participant, cleanup = campaign
    rows = assignment_rows(flow)
    first = next(row for row in rows if row.get("active"))
    second = next(row for row in rows if not row.get("active"))
    first_id, second_id = first["assignment_id"], second["assignment_id"]
    original = flow.client.get(f"/v1/assignments/{first_id}")

    participant.post(f"/v1/contestant/assignments/{second_id}/activate")
    wait_assignment(flow, second_id, assignment_ready)
    wait_assignment(flow, first_id, lambda row: not row.get("active") and not row.get("suspend_pending") and row.get("phase") == "gone")

    participant.post(f"/v1/contestant/assignments/{first_id}/activate")
    restored = wait_assignment(flow, first_id, assignment_ready)
    assert restored["generation"] == first["generation"]
    assert flow.client.get(f"/v1/assignments/{first_id}")["topology"]["name"] == original["topology"]["name"]

    participant.post(f"/v1/contestant/assignments/{second_id}/activate")
    participant.post(f"/v1/contestant/assignments/{first_id}/activate")
    wait_assignment(flow, first_id, assignment_ready)
    flow.client.reset_environment(first_id, timeout=flow.ready_timeout)
    wait_assignment(flow, first_id, lambda row: assignment_ready(row, generation=first["generation"] + 1))
    archive_and_verify(flow, cleanup)
