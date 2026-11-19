"""Worker admission refusal — the ``e2e-worker-admission`` regression.

The deployment campaign is deliberately given an undersized worker lab: three
teams, three scenarios (1, 2 and 3 vCPU), and two workers with 5 vCPU each.
When every team reaches the third scenario, two ``L2-edge`` environments can be
admitted (one per worker, 3 vCPU each) and the third cannot: 3 + 3 > 5 on
either worker, and every later placement is fixed to the worker recorded before
its first Apply.

The regression is about what the control plane does with that refusal. Sysbox
answers ``409 capacity admission rejected: <worker>:capacity_cpu_insufficient``
before it creates a Run. The controller must keep the apply pending, retry the
same key and payload on the same worker, diagnose it as ``waiting_for_worker``
with ``worker_admission_refused``, and never turn it into a payload conflict,
a rebuild or a new generation.

The test does not archive the campaign: the third apply is expected to remain
pending forever on this deliberately undersized lab, so the fixture destroys
the whole ephemeral stack instead. Real host resources are owned and removed by
the worker lab; nothing outside this run is touched.
"""
from __future__ import annotations

import json
import os
from pathlib import Path

import pytest

from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.evidence import Evidence
from tests.e2e.harness.multihost import MultiHostStack
from tests.e2e.harness.package import list_assignments
from tests.e2e.harness.report import Report
from tests.e2e.harness.wait import wait_until
from tests.e2e.infrastructure.lab import LabConfig, WorkerLab

ROOT = Path(__file__).resolve().parents[4]
FIXTURE = Path(__file__).resolve().parents[2] / "fixtures" / "campaign-multihost-deploy.yaml"
ADMISSION_VCPU = int(os.environ.get("E2E_ADMISSION_VCPU", "5"))


def undersized_lab(tmp_path: Path) -> Path:
    """Derive a lab from E2E_WORKER_LAB with less CPU on every worker.

    The source lab is whatever the operator prepared; only the resource size is
    changed, so artifacts, bridge, addresses and preloaded images stay the same.
    """
    source = Path(os.environ["E2E_WORKER_LAB"])
    raw = json.loads(source.read_text())
    for worker in raw["workers"]:
        worker["vcpu"] = ADMISSION_VCPU
    path = tmp_path / "worker-lab-insufficient.json"
    path.write_text(json.dumps(raw, indent=2))
    return path


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    if not os.environ.get("E2E_WORKER_LAB"):
        raise RuntimeError("worker admission E2E requires E2E_WORKER_LAB")
    lab_path = undersized_lab(tmp_path_factory.mktemp("admission-lab"))
    config = LabConfig.load(lab_path)
    with WorkerLab(config) as lab:
        stack = MultiHostStack(lab, tmp_path_factory.mktemp("e2e-admission"))
        evidence = Evidence(lab.run_id)
        try:
            endpoints = stack.start()
            yield stack, endpoints, evidence
        finally:
            evidence.write(lab.run_dir / "admission-evidence.json")
            stack.capture_diagnostics()
            stack.stop()


def wait_assignment_ready(client, assignment_id: str, timeout: float = 900.0) -> None:
    def ready() -> bool:
        for item in client.get("/v1/contestant/me").get("assignments", []):
            if item.get("assignment_id") != assignment_id:
                continue
            if item.get("outcome") == "failed":
                raise AssertionError(
                    f"{assignment_id} failed before admission: {item.get('failure_message') or ''}"
                )
            return item.get("outcome") == "ready"
        return False

    wait_until(f"{assignment_id} to become ready", ready, timeout=timeout, interval=1.0)


def refused_apply(admin, assignment_ids: list[str]):
    """The first assignment whose apply the worker refused, with its view."""
    for assignment_id in assignment_ids:
        view = admin.get(f"/v1/assignments/{assignment_id}/runtime")
        entry = view["generations"][0]
        operation = entry.get("operation") or {}
        if entry.get("diagnosis") == "waiting_for_worker" and operation.get("error_code") == "worker_admission_refused":
            return assignment_id, view
    return None


def test_worker_admission_refusal_waits_without_rebuilding(platform) -> None:
    stack, endpoints, evidence = platform
    admin = AdminSession().login(endpoints)
    flow = CompetitionFlow(admin, Report(), load_fixture(FIXTURE),
                           scenario_root=ROOT / "campaigns/scenarios", ready_timeout=900.0)
    prepared = flow.prepare()
    assert len(prepared.teams) == 3
    flow.open()
    flow.wait_ready()

    clients = {team["team_id"]: team_session(endpoints, team["team_token"]) for team in prepared.teams}
    own = {
        team["team_id"]: [item for item in
                          list_assignments(endpoints, team["team_token"], client=clients[team["team_id"]])
                          if item.get("seat_role") != "blue"]
        for team in prepared.teams
    }
    for team in prepared.teams:
        assert len(own[team["team_id"]]) == 3, own[team["team_id"]]

    # Advance to the second scenario and let every environment become ready;
    # this proves the campaign itself is healthy before the third switch.
    for team in prepared.teams:
        assignment_id = own[team["team_id"]][1]["assignment_id"]
        clients[team["team_id"]].post(f"/v1/contestant/assignments/{assignment_id}/activate")
    for team in prepared.teams:
        wait_assignment_ready(clients[team["team_id"]], own[team["team_id"]][1]["assignment_id"])

    # Switch every team to the 3 vCPU third scenario. Two fit; the third must
    # be refused before a Run exists.
    third = {team["team_id"]: own[team["team_id"]][2]["assignment_id"] for team in prepared.teams}
    for team in prepared.teams:
        clients[team["team_id"]].post(f"/v1/contestant/assignments/{third[team['team_id']]}/activate")

    refused_id, view = wait_until(
        "a worker admission refusal to be journaled",
        lambda: refused_apply(admin, list(third.values())),
        timeout=300.0, interval=2.0,
    )
    entry = view["generations"][0]
    operation = entry["operation"]
    assert view["generation"] == 0
    assert entry["generation"] == 0
    assert entry["worker"] in {worker.name for worker in stack.lab.config.workers}
    assert operation["intent"] == "apply", operation
    assert operation["status"] == "pending", operation
    assert operation["error_code"] == "worker_admission_refused", operation
    assert not any(
        (generation.get("operation") or {}).get("intent") == "rebuild"
        for generation in view["generations"]
    ), view

    rows = {row["assignment_id"]: row for row in
            admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]}
    assert rows[refused_id]["generation"] == 0, rows[refused_id]
    assert rows[refused_id].get("outcome") != "failed", rows[refused_id]

    # The refusal is capacity-specific: the two environments that fit are
    # ready and keep their original generation.
    def rows_for(campaign_id: str) -> dict[str, dict]:
        return {row["assignment_id"]: row
                for row in admin.get(f"/v1/campaigns/{campaign_id}/assignments")["assignments"]}

    def two_ready() -> bool:
        current = rows_for(flow.campaign_id)
        return sum(current[assignment_id].get("outcome") == "ready"
                   for assignment_id in third.values()) == 2

    wait_until("the two environments that fit to become ready", two_ready, timeout=300.0, interval=2.0)
    final_rows = rows_for(flow.campaign_id)
    assert final_rows[refused_id]["generation"] == 0
    assert all(final_rows[assignment_id]["generation"] == 0 for assignment_id in third.values())

    evidence.passed("worker_admission_refused")

    # Archive while one environment was never admitted. Its pending apply must
    # be abandoned on trusted catalog absence, not retried forever; the two live
    # environments are released and both workers finish empty.
    flow.archive()
    flow.wait_cleanup(timeout=600.0)
    assert admin.get(f"/v1/campaigns/{flow.campaign_id}")["state"] == "archived"
    cleanup = stack.cleanup_assertions().verify(flow.campaign_id)
    assert cleanup.clean, cleanup.residual()
    abandoned = rows_for(flow.campaign_id)[refused_id]
    assert abandoned.get("outcome") in ("failed", "destroyed"), abandoned
    evidence.passed("archive_after_refusal")

    (stack.stack.artifact_dir / "worker-admission.json").write_text(
        json.dumps({"refused_assignment": refused_id, "runtime": view,
                    "assignments": {key: final_rows[key] for key in third.values()}}, indent=2) + "\n")
