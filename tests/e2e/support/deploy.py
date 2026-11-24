"""Shared deployment-lab fixture and reference-solver helpers."""
from __future__ import annotations

import os
from pathlib import Path
import time

import pytest

from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import team_session
from tests.e2e.harness.contestants.base import SolveResult
from tests.e2e.harness.contestants.dsh import _model_env
from tests.e2e.harness.contestants.reference import _scenario_config
from tests.e2e.harness.evidence import Evidence
from tests.e2e.harness.multihost import MultiHostStack
from tests.e2e.harness.netns import NetworkNamespace
from tests.e2e.harness.package import list_assignments, prepare_package
from tests.e2e.harness.wgconf import rewrite_endpoint
from tests.e2e.infrastructure.lab import LabConfig, WorkerLab

ROOT = Path(__file__).resolve().parents[3]
FIXTURE = ROOT / "tests/e2e/fixtures/campaign-multihost-deploy.yaml"
EXPLOIT = ROOT / "tests/e2e/harness/contestants/s2_045.py"


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    lab_file = os.environ.get("E2E_WORKER_LAB")
    if not lab_file:
        raise RuntimeError("deployment E2E requires E2E_WORKER_LAB; see tests/e2e/env/worker-lab.example.json")
    driver = os.environ.get("E2E_DEPLOY_DRIVER", "dsh")
    if driver == "dsh" and _model_env() is None:
        pytest.skip("no model gateway configured (DEEPSEEK_API_KEY/LLM_API_KEY)")
    config = LabConfig.load(Path(lab_file))
    with WorkerLab(config) as lab:
        # Three teams play at once on two workers; a capacity keeps placement from pinning the heaviest
        # scenarios to one worker that then refuses the last one for good (docs/guides/run-a-competition.md, "为什么会堵，以及预防").
        stack = MultiHostStack(lab, tmp_path_factory.mktemp("e2e-deploy"), web_host_addr="0.0.0.0",
                               worker_capacity=int(os.environ.get("E2E_WORKER_CAPACITY", "2")))
        evidence = Evidence(lab.run_id)
        # dsh runs in a container on this host, like a contestant shell. The
        # network is shared with the other real-stack suites, so only this
        # suite's own creation is removed.
        stack.stack._ensure_dsh_network()
        try:
            endpoints = stack.start()
            yield stack, endpoints, evidence
        finally:
            evidence.write(lab.run_dir / "deployment-evidence.json")
            stack.capture_diagnostics()
            stack.stop()
            stack.stack._remove_dsh_network()


def observer_ring(admin, campaign_id: str, team_ids: list[str]) -> dict[str, str]:
    """Bind each team as the observer of the next one; a Match keeps the binding."""
    matches = admin.get(f"/v1/campaigns/{campaign_id}/matches")["matches"]
    by_red = {group["red_team_id"]: group["id"] for group in matches}
    assert set(by_red) == set(team_ids), (sorted(by_red), sorted(team_ids))
    for index, red in enumerate(team_ids):
        blue = team_ids[(index + 1) % len(team_ids)]
        admin.post(f"/v1/campaigns/{campaign_id}/matches/{by_red[red]}/observer", {"blue_team_id": blue})
    return {red: team_ids[(index + 1) % len(team_ids)] for index, red in enumerate(team_ids)}


def wait_assignment_ready(client, assignment_id: str, timeout: float = 900.0) -> None:
    deadline = time.monotonic() + timeout
    last = "not listed"
    while True:
        for assignment in client.get("/v1/contestant/me").get("assignments", []):
            if assignment.get("assignment_id") != assignment_id:
                continue
            last = (f"phase={assignment.get('phase')} outcome={assignment.get('outcome')} "
                    f"failure={assignment.get('failure_message') or ''}")
            if assignment.get("outcome") == "ready":
                return
            if assignment.get("outcome") == "failed":
                raise RuntimeError(f"{assignment_id} failed: {last}")
            break
        if time.monotonic() >= deadline:
            raise RuntimeError(f"timed out waiting for {assignment_id}: {last}")
        time.sleep(1.0)


def solve_guest_team(team: dict, index: int, endpoints, stack, admin, campaign_id: str, workspace: Path) -> object:
    """Reference wiring smoke: solve one assignment at a time from the worker
    guest itself, so the tunnel carries real WireGuard traffic to that worker's
    gateway instead of crossing this host's firewall."""
    client = team_session(endpoints, team["team_token"])
    total = 0
    # The observer ring also exposes the observed team's blue lanes; solve only
    # this team's own red assignments.
    assignments = [item for item in
                   list_assignments(endpoints, team["team_token"], client=client)
                   if item.get("seat_role") != "blue"]
    for ordinal, assignment in enumerate(assignments):
        assignment_id = assignment["assignment_id"]
        client.post(f"/v1/contestant/assignments/{assignment_id}/activate")
        wait_assignment_ready(client, assignment_id)
        work = workspace / f"scenario-{ordinal}"
        work.mkdir(parents=True, exist_ok=True, mode=0o700)
        package = prepare_package(endpoints, team["team_token"], work,
                                  assignment_id=assignment_id, client=client)
        rows = {row["assignment_id"]: row for row in
                admin.get(f"/v1/campaigns/{campaign_id}/assignments")["assignments"]}
        topology = rows[assignment_id]["topology_name"]
        worker = stack.placement(topology)
        guest = stack.lab.guests[worker]
        nodes = admin.get(f"/v1/assignments/{assignment_id}")["topology"]["nodes"]
        address = next((node["address"].split("/")[0] for node in nodes
                        if node["address"].split("/")[0].endswith(".10")),
                       nodes[0]["address"].split("/")[0])
        target, port = address, 8080
        path, flag_path = _scenario_config(assignment.get("display_name", ""))
        # Teams can share a worker; /tmp is per guest, not per team.
        # wg-quick requires the file stem to be a short, valid interface name.
        remote = f"/tmp/wg{index}{ordinal}.conf"
        script = f"/tmp/sysfield-deploy-exploit-{index}-{ordinal}.py"
        with NetworkNamespace(link_index=index * 10 + ordinal, runner=guest.root_runner()) as namespace:
            rewrite_endpoint(package.wg_conf, namespace.host_ip)
            guest.write(remote, package.wg_conf.read_bytes())
            try:
                up = namespace.run(["wg-quick", "up", remote])
                assert up.returncode == 0, up.stderr
                guest.write(script, EXPLOIT.read_bytes())
                for attempt in range(3):
                    hit = namespace.run(["python3", script, target, str(port), "30", path, flag_path],
                                        timeout=45)
                    if hit.returncode == 0:
                        break
                    time.sleep(5)
                assert hit.returncode == 0, hit.stderr
            finally:
                namespace.run(["wg-quick", "down", remote])
                guest.run(f"sudo rm -f {remote} {script}", check=False)
        submitted = APIClient(endpoints.web, HTTPTransport(cookie_opener())).post_bearer(
            f"/v1/contestant/assignments/{assignment_id}/submit",
            {"flag": hit.stdout.strip()}, package.agent_token)
        if submitted["status"] != "correct":
            return SolveResult(status=submitted["status"], score=total)
        total += submitted["score_delta"]
    return SolveResult(status="correct", score=total)


def placement_entries(admin, campaign_id: str) -> dict[str, dict]:
    entries = {}
    for row in admin.get(f"/v1/campaigns/{campaign_id}/assignments")["assignments"]:
        entries[row["assignment_id"]] = {
            "team_id": row["team_id"], "topology": row["topology_name"],
            "revision_id": row["scenario_revision_id"], "generation": row["generation"],
        }
    return entries
