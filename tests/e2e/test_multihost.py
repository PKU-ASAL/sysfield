"""Multi-host acceptance — the ``e2e-multihost`` suite.

The control plane runs on this host and runs no Sysbox; every execution host
is a Firecracker guest with a complete Sysbox of its own, described by the
worker lab file (``E2E_WORKER_LAB``). The suite follows
the documented operator procedure to join the workers, then proves on real
infrastructure that each worker is ready and that a whole campaign runs on the
workers that hold its environments: placement, access, flags and both boards,
observation, a contestant reset with the old access revoked, archive and
cleanup. The run's evidence must satisfy ``multihost_acceptance.assess``.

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
from contextlib import contextmanager
from datetime import datetime, timedelta, timezone
from pathlib import Path

import pytest

from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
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
from tests.e2e.suites.multihost_acceptance import assess

ROOT = Path(__file__).resolve().parents[2]
EXPLOIT = ROOT / "tests/e2e/harness/contestants/s2_045.py"
GUEST_EXPLOIT = "/tmp/sysfield-e2e-s2-045.py"
B_PUBLISHER = "e2e-analysis"
B_DEDUCTION_BASIS_POINTS = 2500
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

    def passed(self, check: str) -> None:
        self.data["checks"][check] = "passed"

    def document(self) -> dict:
        return dict(self.data, workers=list(self.data["workers"].values()))

    def write(self, path: Path) -> None:
        path.write_text(json.dumps(self.document(), indent=2))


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


@contextmanager
def tunnel(guest, wg_conf: Path, index: int):
    """Join a team's tunnel from a private network namespace inside the worker guest."""
    with NetworkNamespace(link_index=index, runner=guest.root_runner()) as namespace:
        rewrite_endpoint(wg_conf, namespace.host_ip)
        remote = f"/tmp/{wg_conf.name}"
        guest.write(remote, wg_conf.read_bytes())
        try:
            up = namespace.run(["wg-quick", "up", remote])
            assert up.returncode == 0, up.stderr
            yield namespace
        finally:
            namespace.run(["wg-quick", "down", remote])
            guest.run(f"sudo rm -f {remote}", check=False)


def http_status(namespace, address: str) -> subprocess.CompletedProcess:
    return namespace.run(["curl", "-s", "-o", "/dev/null", "--connect-timeout", "3", "-m", "10", "-w", "%{http_code}", f"http://{address}:8080/"])


def reach_through_gateway(guest, package, index: int, address: str, other_address: str | None, *, read_flag: bool = False) -> str:
    """Reach the team's own environment through its tunnel and nothing else; optionally read its flag."""
    with tunnel(guest, package.wg_conf, index) as namespace:
        status = http_status(namespace, address)
        assert status.stdout == "200", f"own environment: {status.stdout!r} rc={status.returncode}"
        assert "latest handshake" in namespace.run(["wg", "show"]).stdout
        if other_address:
            assert http_status(namespace, other_address).returncode != 0, "another team's environment is reachable"
        if not read_flag:
            return ""
        guest.write(GUEST_EXPLOIT, EXPLOIT.read_bytes())
        try:
            exploited = namespace.run(["python3", GUEST_EXPLOIT, address, "8080", "30"])
        finally:
            guest.run(f"rm -f {GUEST_EXPLOIT}", check=False)
        assert exploited.returncode == 0, "the reference exploit read no flag through the tunnel"
        return exploited.stdout.strip()


def submit_flag(endpoints, package, flag: str) -> dict:
    client = APIClient(endpoints.web, HTTPTransport(cookie_opener()))
    return client.post_bearer(f"/v1/contestant/assignments/{package.assignment_id}/submit", {"flag": flag}, package.agent_token)


def standing(admin, campaign_id: str, team_id: str) -> dict | None:
    rows = admin.get(f"/v1/scoreboard?campaign_id={campaign_id}").get("standings", [])
    return next((row for row in rows if row.get("campaign_id") == campaign_id and row.get("team_id") == team_id), None)


def environments(admin, stack, campaign_id: str) -> dict[str, dict]:
    """Each team's current environment as the control plane and the workers report it."""
    entries = {}
    for row in admin.get(f"/v1/campaigns/{campaign_id}/assignments")["assignments"]:
        detail = admin.get(f"/v1/assignments/{row['assignment_id']}")
        entries[row["team_id"]] = {
            "assignment_id": row["assignment_id"], "topology": row["topology_name"],
            "revision_id": row["scenario_revision_id"],
            # The current generation: a failed first apply is retried as a new one by the
            # control plane, and only the current generation's archive exists.
            "generation": row["generation"], "worker": stack.placement(row["topology_name"]),
            "address": detail["topology"]["nodes"][0]["address"].split("/")[0]}
    return entries


def test_campaign_runs_on_the_workers(platform, request) -> None:
    stack, endpoints, evidence = platform
    workers = stack.lab.config.workers
    guests = stack.lab.guests
    # One single-vCPU environment per worker vCPU: Sysbox fills workers in order, so every worker gets some.
    team_count = sum(worker.vcpu for worker in workers) // SCENARIO_VCPU
    fixture = CampaignFixture(campaign_id="multihost", name="Multi-host acceptance",
                              teams=[Team(f"team-{i}", f"Team {i}") for i in range(team_count)], scenarios=[SCENARIO],
                              reset_max=1)
    admin = AdminSession().login(endpoints)
    started = time.time_ns()
    cleanup = stack.cleanup_assertions()
    flow = CompetitionFlow(admin, Report(), fixture, scenario_root=ROOT / "campaigns/scenarios",
                           ready_timeout=600.0, absence_probe=cleanup.verify)
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()
    campaign = admin.get(f"/v1/campaigns/{flow.campaign_id}")
    assert campaign["state"] == "committed" and len(campaign["teams"]) == team_count
    assert len(admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]) == team_count
    evidence.passed("campaign_team_creation")
    revision = prepared.revision_ids[SCENARIO]
    assert revision in [item["revision_id"] for item in admin.get("/v1/scenarios")["scenarios"]]

    flow.open()
    flow.wait_ready()
    entries = environments(admin, stack, flow.campaign_id)
    by_worker = {worker.name: [e for e in entries.values() if e["worker"] == worker.name] for worker in workers}
    assert len(entries) == team_count and all(by_worker.values()), {k: len(v) for k, v in by_worker.items()}
    # The import published the scenario to every worker; each of them has now run it.
    assert all(e["revision_id"] == revision for e in entries.values())
    evidence.passed("scenario_import")

    # The environment's containers exist on the worker Sysbox reports, and nowhere else.
    for worker in workers:
        running = guests[worker.name].text("docker ps --format '{{.Label \"sysbox.topology\"}}'").split()
        assert sorted(t for t in running if t) == sorted(e["topology"] for e in by_worker[worker.name])
        evidence.worker(worker.name)["environment_placement"] = "passed"

    # Each team's package leads to the gateway of the worker that holds its environment.
    # The first team on every worker also solves the scenario through that tunnel.
    sessions = {team["team_id"]: team_session(endpoints, team["team_token"]) for team in prepared.teams}
    solvers = {by_worker[worker.name][0]["assignment_id"] for worker in workers}
    packages, flags = {}, {}
    with tempfile.TemporaryDirectory(prefix="sysfield-e2e-multihost-") as raw:
        for index, team in enumerate(prepared.teams):
            entry = entries[team["team_id"]]
            worker = next(w for w in workers if w.name == entry["worker"])
            package = prepare_package(endpoints, team["team_token"], Path(raw) / team["team_id"],
                                      assignment_id=entry["assignment_id"], client=sessions[team["team_id"]])
            assert f"{worker.address}:" in package.wg_conf.read_text(), "package names another worker's gateway"
            other = next((e["address"] for t, e in entries.items() if t != team["team_id"]), None)
            solves = entry["assignment_id"] in solvers
            flag = reach_through_gateway(guests[worker.name], package, index, entry["address"], other, read_flag=solves)
            packages[team["team_id"]] = package
            if solves:
                flags[team["team_id"]] = flag
        for worker in workers:
            evidence.worker(worker.name)["wireguard_handshake"] = "passed"

        # A flag read on one worker scores on the control plane; a wrong or repeated one does not.
        assert len(set(flags.values())) == len(flags) == len(workers), "each environment has its own flag"
        for team_id, flag in flags.items():
            wrong = submit_flag(endpoints, packages[team_id], "0" * 64)
            assert wrong["status"] != "correct" and wrong["score_delta"] == 0
            accepted = submit_flag(endpoints, packages[team_id], flag)
            assert accepted["status"] == "correct" and accepted["score_delta"] > 0, accepted
            assert submit_flag(endpoints, packages[team_id], flag)["score_delta"] == 0
        stolen = submit_flag(endpoints, packages[list(flags)[0]], flags[list(flags)[1]])
        assert stolen["status"] != "correct" and stolen["score_delta"] == 0, "another team's flag scored"
        evidence.passed("flag_submission")

        scores = {team["team_id"]: (standing(admin, flow.campaign_id, team["team_id"]) or {}).get("score", 0) for team in prepared.teams}
        assert all(scores[team_id] > 0 for team_id in flags), scores
        assert all(score == 0 for team_id, score in scores.items() if team_id not in flags), scores
        evidence.passed("a_leaderboard")

        # The B board applies a published deduction to one solver and leaves the A board alone.
        deducted = list(flags)[0]
        now = datetime.now(timezone.utc)
        admin.post(f"/v1/campaigns/{flow.campaign_id}/b-score/config",
                   {"publisher": B_PUBLISHER, "accept_until": (now + timedelta(hours=8)).isoformat()})
        publisher = admin.post("/v1/credentials", {
            "name": B_PUBLISHER, "service": B_PUBLISHER, "campaign_id": flow.campaign_id,
            "scopes": ["scoring:adjustment:write"], "expires_at": (now + timedelta(hours=1)).isoformat()})["token"]
        APIClient(endpoints.web, HTTPTransport(cookie_opener())).post_bearer("/v1/scoring-adjustments", {
            "request_id": f"e2e-{flow.campaign_id}", "assignment_id": entries[deducted]["assignment_id"],
            "scenario_revision_id": revision, "generation": entries[deducted]["generation"],
            "version": 1, "deduction_basis_points": B_DEDUCTION_BASIS_POINTS, "reason": "multi-host acceptance"}, publisher)

        def deduction_applied():
            snapshot = admin.get(f"/v1/campaigns/{flow.campaign_id}/b-score/snapshot")
            target = next((t for t in snapshot["targets"] if t["assignment_id"] == entries[deducted]["assignment_id"]), None)
            if not target or target["applied_basis_points"] != B_DEDUCTION_BASIS_POINTS or target["status"] != "current":
                return None
            return {row["team_id"]: row for row in snapshot["standings"]}
        b_board = wait_until("B board deduction applied", deduction_applied, timeout=120, interval=3)
        assert b_board[deducted]["base_score"] == scores[deducted]
        assert 0 < b_board[deducted]["score"] < scores[deducted], b_board[deducted]
        untouched = list(flags)[1]
        assert b_board[untouched]["score"] == b_board[untouched]["base_score"] == scores[untouched]
        assert (standing(admin, flow.campaign_id, deducted) or {}).get("score") == scores[deducted], "the A board changed"
        evidence.passed("b_deduction")

        # Events of each environment are committed to the archive of its own worker only.
        for worker in workers:
            guest = guests[worker.name]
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
            guest = guests[entry["worker"]]
            directory = f"{GUEST_DATA}/campaigns/observations/{entry['topology']}"
            exported, checkpoint = export_snapshot(admin, entry["assignment_id"], entry["generation"])
            assert checkpoint["complete"] and exported
            # The export is the committed prefix of that worker's archive: same events, same order.
            archived = guest.text(f"sudo sh -c 'cat {directory}/events-*.jsonl' | python3 -c "
                                  "'import json,sys; [print(json.loads(line)[\"event_id\"]) for line in sys.stdin]'").split()
            assert [frame["event_id"] for frame in exported] == archived[:len(exported)]
            assert len(exported) >= checkpoint["count"] > 0
        evidence.passed("export_integrity")
        evidence.data["environments"] = [
            {"assignment_id": e["assignment_id"], "worker": e["worker"], "generation": e["generation"]} for e in entries.values()]

        # The online view is fed by each worker's consumer through the control plane's ingest.
        for entry in entries.values():
            def visible(assignment=entry["assignment_id"]):
                return gateway_events(admin, assignment, started)["data"]["result"]
            streams = wait_until("worker events in the online view", visible, timeout=180, interval=5)
            assert all(stream["stream"]["topology"] == entry["topology"] for stream in streams)
        evidence.passed("observation_read")

        # A contestant reset replaces the environment with a new generation. The old
        # generation is released on its worker, its access stops working and its flag
        # no longer scores; the score already earned stays.
        team = next(t for t in prepared.teams if t["team_id"] == deducted)
        before = entries[deducted]
        assert sessions[deducted].reset_environment(before["assignment_id"], timeout=900)["status"] == "succeeded"
        after = environments(admin, stack, flow.campaign_id)[deducted]
        assert after["generation"] == before["generation"] + 1 and after["topology"] != before["topology"]
        assert before["topology"] not in guests[before["worker"]].text("docker ps -a --format '{{.Label \"sysbox.topology\"}}'").split()
        assert not stack.topologies(before["worker"], before["topology"]), "the old generation is still known to its worker"
        with tunnel(guests[before["worker"]], packages[deducted].wg_conf, len(prepared.teams)) as namespace:
            assert http_status(namespace, before["address"]).returncode != 0, "the old environment still answers"
            assert http_status(namespace, after["address"]).returncode != 0, "the old access reaches the new environment"
            assert "latest handshake" not in namespace.run(["wg", "show"]).stdout, "the revoked peer still completes a handshake"
        evidence.passed("access_revocation")
        fresh = prepare_package(endpoints, team["team_token"], Path(raw) / "after-reset",
                                assignment_id=after["assignment_id"], client=sessions[deducted])
        holder = next(w for w in workers if w.name == after["worker"])
        assert f"{holder.address}:" in fresh.wg_conf.read_text(), "the new package names another worker's gateway"
        new_flag = reach_through_gateway(guests[after["worker"]], fresh, len(prepared.teams) + 1, after["address"], None, read_flag=True)
        assert new_flag != flags[deducted]
        stale = submit_flag(endpoints, fresh, flags[deducted])
        assert stale["status"] != "correct" and stale["score_delta"] == 0
        assert submit_flag(endpoints, fresh, new_flag)["score_delta"] == 0, "one objective scored twice across generations"
        assert (standing(admin, flow.campaign_id, deducted) or {}).get("score") == scores[deducted]
        evidence.data["reset"] = {"assignment_id": after["assignment_id"], "from_worker": before["worker"], "to_worker": after["worker"],
                                  "generation": after["generation"]}

    flow.archive()
    flow.wait_cleanup(timeout=300.0)
    assert admin.get(f"/v1/campaigns/{flow.campaign_id}")["state"] == "archived"
    evidence.passed("archive")
    result = cleanup.verify(flow.campaign_id)
    assert result.clean, result.residual()
    for worker in workers:
        guest = guests[worker.name]
        assert guest.text("docker network ls --filter name=sysbox- -q | wc -l") == "0"
        assert kernel_faults(guest) == 0
        evidence.worker(worker.name)["resource_cleanup"] = "passed"
    evidence.passed("cleanup_inventory")


def test_the_run_is_accepted(platform) -> None:
    """The evidence of this run is complete: every worker check and every platform check passed."""
    _, _, evidence = platform
    assessment = assess(evidence.document())
    assert assessment["accepted"], assessment["issues"]
