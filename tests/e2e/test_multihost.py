"""Multi-host acceptance — the ``e2e-multihost`` suite.

The control plane runs on this host and runs no Sysbox; every execution host
is a Firecracker guest with a complete Sysbox of its own, described by the
worker lab file (``E2E_WORKER_LAB``). The suite follows
the documented operator procedure to join the workers, then proves on real
infrastructure that each worker is ready and that a campaign's environments
are created, reached, observed and cleaned up on the workers that hold them.

It needs KVM, an operator-prepared management bridge with one tap per worker,
the worker kernel and rootfs artifacts, an explicit ``SYSBOX_IMAGE`` and
``E2E_OBSERVATION_SOURCE_IMAGE``. It does not need root. See
deploy/test/worker-vm/README.md.
"""
from __future__ import annotations

import json
import os
import subprocess
import tempfile
import time
import urllib.request
from pathlib import Path

import pytest

from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CampaignFixture, CompetitionFlow, Team
from tests.e2e.harness.export import export_snapshot
from tests.e2e.harness.multihost import GATEWAY_CONTROL_PORT, GUEST_DATA, INVENTORY_PORT, MultiHostStack
from tests.e2e.harness.netns import NetworkNamespace
from tests.e2e.harness.observability import gateway_events
from tests.e2e.harness.package import prepare_package
from tests.e2e.harness.report import Report
from tests.e2e.harness.wait import wait_until
from tests.e2e.harness.wgconf import rewrite_endpoint
from tests.e2e.infrastructure.lab import LabConfig, WorkerLab

ROOT = Path(__file__).resolve().parents[2]
SCENARIO = "test-L1-struts2-rce"  # one Docker node, one vCPU, HTTP on 8080
SCENARIO_VCPU = 1
WRITE_PRESSURE_MIB = 1024


class Evidence:
    """What each worker and the platform were actually seen to do in this run."""

    def __init__(self, run_id: str):
        commit = subprocess.run(["git", "rev-parse", "HEAD"], cwd=ROOT, capture_output=True, text=True).stdout.strip()
        dirty = subprocess.run(["git", "status", "--porcelain"], cwd=ROOT, capture_output=True, text=True).stdout.strip()
        # A commit only identifies what ran if nothing on top of it was modified.
        self.data = {"run_id": run_id, "commit": commit, "tree_clean": not dirty, "workers": {}, "checks": {}}

    def worker(self, name: str, **identity) -> dict:
        record = self.data["workers"].setdefault(name, {"name": name, "checks": {}})
        record.update(identity)
        return record["checks"]

    def write(self, path: Path) -> None:
        document = dict(self.data, workers=list(self.data["workers"].values()))
        path.write_text(json.dumps(document, indent=2))


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    lab_file = os.environ.get("E2E_WORKER_LAB")
    if not lab_file:
        raise RuntimeError("multi-host E2E requires E2E_WORKER_LAB; see tests/e2e/env/worker-lab.example.json")
    config = LabConfig.load(Path(lab_file))
    with WorkerLab(config) as lab:
        stack = MultiHostStack(lab, tmp_path_factory.mktemp("e2e-multihost"))
        evidence = Evidence(lab.run_id)
        try:
            endpoints = stack.start()
            yield stack, endpoints, evidence
        finally:
            evidence.write(lab.run_dir / "evidence.json")
            stack.capture_diagnostics()
            stack.stop()


def get_json(url: str):
    with urllib.request.urlopen(url, timeout=10) as response:
        return json.load(response)


def kernel_faults(guest) -> int:
    return int(guest.text("sudo dmesg | grep -cE 'BUG:|Oops|Call Trace' || true"))


def test_every_worker_is_ready(platform) -> None:
    stack, _, evidence = platform
    for worker in stack.lab.config.workers:
        guest = stack.lab.guests[worker.name]
        checks = evidence.worker(
            worker.name, agent_id=worker.name,
            host_identity=guest.text("cat /etc/machine-id"), boot_id=guest.text("cat /proc/sys/kernel/random/boot_id"))

        # A real, separate host: its own machine identity, not a container on this one.
        assert guest.text("systemd-detect-virt") == "kvm"
        assert guest.text("findmnt -no PROPAGATION /run") == "shared"
        assert guest.text("sudo systemctl --failed --no-legend | wc -l") == "0"

        # The guest kernel survives sustained writes with page-cache reclaim on both disks.
        for directory in ("/var/tmp", f"{GUEST_DATA}/campaigns"):
            guest.run(f"sudo sh -c 'dd if=/dev/zero of={directory}/.pressure bs=1M count={WRITE_PRESSURE_MIB} status=none "
                      f"&& sync && echo 3 > /proc/sys/vm/drop_caches && rm {directory}/.pressure && sync'", timeout=300)
        assert kernel_faults(guest) == 0

        services = guest.text("docker ps --format '{{.Label \"com.docker.compose.service\"}}' | sort | tr '\\n' ' '").split()
        assert services == ["access", "observation-consumer", "observation-reader", "resource-exporter",
                            "sysbox-agent", "sysbox-api", "sysbox-host", "sysbox-postgres", "tetragon"], services
        checks["docker_container"] = "passed"

        # Its own Sysbox knows exactly one agent, itself, and accepts its host-signed inventory.
        assert stack.agent(worker.name)["status"] == "online"
        assert stack.sysbox(worker.name, f"/v1/agents/{worker.name}/inventory")["agent_id"] == worker.name
        checks["sysbox_registration"] = "passed"

        # The control plane's view of this worker's occupied subnets.
        subnets = get_json(f"http://{worker.address}:{INVENTORY_PORT}/network-subnets")
        assert isinstance(subnets, list) and subnets, subnets
        checks["inventory"] = "passed"

        with urllib.request.urlopen(f"http://{worker.address}:{GATEWAY_CONTROL_PORT}/health", timeout=5) as response:
            assert response.status == 200

        source = guest.text("docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' sysfield-worker-tetragon-1")
        assert json.loads(guest.text(f"curl -fsS -m 5 http://{source}:2113/health"))["ready"] is True
        checks["tetragon_reader"] = "passed"


def reach_through_gateway(guest, package, index: int, address: str, other_address: str | None) -> None:
    """Join the team's tunnel from a private network namespace inside the worker guest."""
    with NetworkNamespace(link_index=index, runner=guest.root_runner()) as namespace:
        rewrite_endpoint(package.wg_conf, namespace.host_ip)
        remote = f"/tmp/{package.wg_conf.name}"
        guest.write(remote, package.wg_conf.read_bytes())
        try:
            up = namespace.run(["wg-quick", "up", remote])
            assert up.returncode == 0, up.stderr
            status = namespace.run(["curl", "-s", "-o", "/dev/null", "-m", "10", "-w", "%{http_code}", f"http://{address}:8080/"])
            assert status.stdout == "200", f"own environment: {status.stdout!r} rc={status.returncode}"
            assert "latest handshake" in namespace.run(["wg", "show"]).stdout
            if other_address:
                blocked = namespace.run(["curl", "-s", "-o", "/dev/null", "--connect-timeout", "3", "-m", "4", f"http://{other_address}:8080/"])
                assert blocked.returncode != 0, "another team's environment is reachable"
        finally:
            namespace.run(["wg-quick", "down", remote])
            guest.run(f"sudo rm -f {remote}", check=False)


def test_campaign_runs_on_the_workers(platform, request) -> None:
    stack, endpoints, evidence = platform
    workers = stack.lab.config.workers
    # One single-vCPU environment per worker vCPU: Sysbox fills workers in order, so every worker gets some.
    team_count = sum(worker.vcpu for worker in workers) // SCENARIO_VCPU
    fixture = CampaignFixture(campaign_id="multihost", name="Multi-host acceptance",
                              teams=[Team(f"team-{i}", f"Team {i}") for i in range(team_count)], scenarios=[SCENARIO])
    admin = AdminSession().login(endpoints)
    started = time.time_ns()
    cleanup = stack.cleanup_assertions()
    flow = CompetitionFlow(admin, Report(), fixture, scenario_root=ROOT / "campaigns/scenarios",
                           ready_timeout=600.0, absence_probe=cleanup.verify)
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()
    flow.open()
    flow.wait_ready()

    entries = {}
    for row in admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]:
        detail = admin.get(f"/v1/assignments/{row['assignment_id']}")
        entries[row["team_id"]] = {
            "assignment_id": row["assignment_id"], "topology": row["topology_name"],
            # The current generation: a failed first apply is retried as a new one by the
            # control plane, and only the current generation's archive exists.
            "generation": row["generation"], "worker": stack.placement(row["topology_name"]),
            "address": detail["topology"]["nodes"][0]["address"].split("/")[0]}
    by_worker = {worker.name: [e for e in entries.values() if e["worker"] == worker.name] for worker in workers}
    assert len(entries) == team_count and all(by_worker.values()), {k: len(v) for k, v in by_worker.items()}

    # The environment's containers exist on the worker Sysbox reports, and nowhere else.
    for worker in workers:
        running = stack.lab.guests[worker.name].text("docker ps --format '{{.Label \"sysbox.topology\"}}'").split()
        assert sorted(t for t in running if t) == sorted(e["topology"] for e in by_worker[worker.name])
        evidence.worker(worker.name)["environment_placement"] = "passed"

    # Each team's package leads to the gateway of the worker that holds its environment.
    with tempfile.TemporaryDirectory(prefix="sysfield-e2e-multihost-") as raw:
        for index, team in enumerate(prepared.teams):
            entry = entries[team["team_id"]]
            worker = next(w for w in workers if w.name == entry["worker"])
            package = prepare_package(endpoints, team["team_token"], Path(raw) / team["team_id"],
                                      assignment_id=entry["assignment_id"], client=team_session(endpoints, team["team_token"]))
            assert f"{worker.address}:" in package.wg_conf.read_text(), "package names another worker's gateway"
            other = next((e["address"] for t, e in entries.items() if t != team["team_id"]), None)
            reach_through_gateway(stack.lab.guests[worker.name], package, index, entry["address"], other)
    for worker in workers:
        evidence.worker(worker.name)["wireguard_handshake"] = "passed"

    # Events of each environment are committed to the archive of its own worker only.
    for worker in workers:
        guest = stack.lab.guests[worker.name]
        archived = guest.text(f"sudo ls {GUEST_DATA}/campaigns/observations").split()
        assert sorted(archived) == sorted(e["topology"] for e in by_worker[worker.name])
        for entry in by_worker[worker.name]:
            directory = f"{GUEST_DATA}/campaigns/observations/{entry['topology']}"
            assert json.loads(guest.text(f"sudo cat {directory}/manifest.json"))["segments"]
            assert int(guest.text(f"sudo sh -c 'cat {directory}/events-*.jsonl | wc -l'")) > 0
        evidence.worker(worker.name)["attributed_event"] = "passed"

    # The control plane holds none of these archives; it reads each from the worker that does.
    assert not list((stack.stack.artifact_dir / "state").glob("campaigns/observations/*"))
    for entry in entries.values():
        guest = stack.lab.guests[entry["worker"]]
        directory = f"{GUEST_DATA}/campaigns/observations/{entry['topology']}"
        exported, checkpoint = export_snapshot(admin, entry["assignment_id"], entry["generation"])
        assert checkpoint["complete"] and exported
        # The export is the committed prefix of that worker's archive: same events, same order.
        archived = guest.text(f"sudo sh -c 'cat {directory}/events-*.jsonl' | python3 -c "
                              "'import json,sys; [print(json.loads(line)[\"event_id\"]) for line in sys.stdin]'").split()
        assert [frame["event_id"] for frame in exported] == archived[:len(exported)]
        assert len(exported) >= checkpoint["count"] > 0
    evidence.data["checks"]["export_integrity"] = "passed"
    evidence.data["environments"] = [
        {"assignment_id": e["assignment_id"], "worker": e["worker"], "generation": e["generation"]} for e in entries.values()]

    # The online view is fed by each worker's consumer through the control plane's ingest.
    for entry in entries.values():
        def visible(assignment=entry["assignment_id"]):
            return gateway_events(admin, assignment, started)["data"]["result"]
        streams = wait_until("worker events in the online view", visible, timeout=180, interval=5)
        assert all(stream["stream"]["topology"] == entry["topology"] for stream in streams)
    evidence.data["checks"]["observation_read"] = "passed"

    flow.archive()
    flow.wait_cleanup(timeout=300.0)
    result = cleanup.verify(flow.campaign_id)
    assert result.clean, result.residual()
    for worker in workers:
        guest = stack.lab.guests[worker.name]
        assert guest.text("docker network ls --filter name=sysbox- -q | wc -l") == "0"
        assert kernel_faults(guest) == 0
        evidence.worker(worker.name)["resource_cleanup"] = "passed"
