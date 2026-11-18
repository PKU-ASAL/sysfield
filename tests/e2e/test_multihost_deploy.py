"""Deployment-level acceptance — the ``e2e-multihost-deploy`` suite.

The control plane runs on this host and runs no Sysbox; two Firecracker guests
are execution hosts with their own complete Sysbox. Three teams import three
L1/L2 scenarios, solve every assignment in order through the real WireGuard
data plane (headless dsh by default, the deterministic reference solver only
for wiring smoke), switch between scenarios, and expose the blue path: each
team is the observer of another, exports its committed archive, and compares
that export with the worker's own records. The A board is read from the
platform; the B board is derived with an environment-default deduction and one
objective override. Archive and cleanup end the run.

``E2E_DEPLOY_DRIVER=reference`` runs the same wiring without a model gateway and
is explicitly not an acceptance result.
"""

from __future__ import annotations

import json
import os
import tempfile
import time
import urllib.request
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timedelta, timezone
from pathlib import Path

import pytest

from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.contestants.base import SolveContext, SolveResult
from tests.e2e.harness.contestants.dsh import DshContestant, _model_env
from tests.e2e.harness.contestants.reference import _scenario_config
from tests.e2e.harness.evidence import Evidence
from tests.e2e.harness.export import export_snapshot, export_status
from tests.e2e.harness.multihost import GUEST_DATA, INVENTORY_PORT, MultiHostStack
from tests.e2e.harness.netns import NetworkNamespace
from tests.e2e.harness.observability import gateway_events
from tests.e2e.harness.package import list_assignments, prepare_package
from tests.e2e.harness.report import Report
from tests.e2e.harness.wait import wait_until
from tests.e2e.harness.wgconf import rewrite_endpoint
from tests.e2e.infrastructure.lab import LabConfig, WorkerLab
from tests.e2e.suites.multihost_acceptance import assess

ROOT = Path(__file__).resolve().parents[2]
FIXTURE = Path(__file__).resolve().parent / "fixtures" / "campaign-multihost-deploy.yaml"
B_PUBLISHER = "e2e-analysis"
B_BASELINE_BASIS_POINTS = 1000
SCENARIOS = ("test-L1-struts2-rce", "test-L2-struts2-records", "test-L2-edge-portal-records")
EXPLOIT = ROOT / "tests/e2e/harness/contestants/s2_045.py"

DEPLOY_CHECKS = (
    "campaign_team_creation", "scenario_import", "multi_scenario_switch",
    "dsh_solve", "flag_submission", "a_leaderboard", "blue_export",
    "observation_read", "b_baseline", "archive", "cleanup_inventory",
)
# The reference solver reads one flag per scenario; the smoke proves the wiring
# (campaign, switching, placement, blue path, boards, cleanup) but not that
# every objective of a multi-flag assignment was solved.
SMOKE_CHECKS = (
    "campaign_team_creation", "scenario_import", "multi_scenario_switch",
    "reference_smoke", "a_leaderboard", "blue_export", "observation_read",
    "b_baseline", "archive", "cleanup_inventory",
)




def get_json(url: str):
    with urllib.request.urlopen(url, timeout=10) as response:
        return json.load(response)


def kernel_faults(guest) -> int:
    return int(guest.text("sudo dmesg | grep -cE 'BUG:|Oops|Call Trace' || true"))


def standing(admin, campaign_id: str, team_id: str) -> dict | None:
    rows = admin.get(f"/v1/scoreboard?campaign_id={campaign_id}").get("standings", [])
    return next((row for row in rows if row.get("campaign_id") == campaign_id and row.get("team_id") == team_id), None)


def http_status(namespace, address: str, port: int = 8080) -> str:
    probe = namespace.run(["curl", "-s", "-o", "/dev/null", "--connect-timeout", "3", "-m", "10",
                           "-w", "%{http_code}", f"http://{address}:{port}/"])
    return probe.stdout.strip()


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
        stack = MultiHostStack(lab, tmp_path_factory.mktemp("e2e-deploy"),
                               web_host_addr="0.0.0.0")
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


def worker_readiness(stack, evidence) -> None:
    for worker in stack.lab.config.workers:
        guest = stack.lab.guests[worker.name]
        checks = evidence.worker(
            worker.name, agent_id=worker.name,
            host_identity=guest.text("cat /etc/machine-id"),
            boot_id=guest.text("cat /proc/sys/kernel/random/boot_id"),
        )
        assert guest.text("systemd-detect-virt") == "kvm"
        assert kernel_faults(guest) == 0
        services = guest.text("docker ps --format '{{.Label \"com.docker.compose.service\"}}' | sort | tr '\\n' ' '").split()
        assert services == ["access", "observation-consumer", "observation-reader", "resource-exporter",
                            "sysbox-agent", "sysbox-api", "sysbox-host", "sysbox-postgres", "tetragon"], services
        checks["docker_container"] = "passed"
        assert stack.agent(worker.name)["status"] == "online"
        assert stack.sysbox(worker.name, f"/v1/agents/{worker.name}/inventory")["agent_id"] == worker.name
        checks["sysbox_registration"] = "passed"
        subnets = get_json(f"http://{worker.address}:{INVENTORY_PORT}/network-subnets")
        assert isinstance(subnets, list) and subnets
        checks["inventory"] = "passed"
        source = guest.text("docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' sysfield-worker-tetragon-1")

        def sensor_ready():
            probe = guest.run(f"curl -fsS -m 5 http://{source}:2113/health", check=False)
            if probe.returncode != 0:
                return False
            return json.loads(probe.stdout.decode())["ready"] is True

        wait_until(f"{worker.name} observation source ready", sensor_ready, timeout=180, interval=5)
        checks["tetragon_reader"] = "passed"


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
        remote = f"/tmp/{package.wg_conf.name}"
        script = "/tmp/sysfield-deploy-exploit.py"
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


def solve_teams(driver: str, prepared, endpoints, workspace: Path, diagnostics: Path,
                stack, admin, campaign_id: str) -> dict:
    team_ids = [team["team_id"] for team in prepared.teams]
    if driver == "reference":
        def solve(index: int):
            return solve_guest_team(prepared.teams[index], index, endpoints, stack, admin,
                                    campaign_id, workspace)

        with ThreadPoolExecutor(max_workers=len(team_ids)) as pool:
            results = list(pool.map(solve, range(len(prepared.teams))))
        return {team["team_id"]: result for team, result in zip(prepared.teams, results)}

    contexts = {}
    for team in prepared.teams:
        work = workspace / team["team_id"]
        work.mkdir(parents=True, exist_ok=True, mode=0o700)
        contexts[team["team_id"]] = SolveContext(endpoints, team["team_token"], work)

    def solve(team_id: str):
        contestant = DshContestant(
            artifact_dir=diagnostics / team_id,
            attempts=2, timeout=1800.0, endpoint_host=None,
        )
        return contestant.solve_all(contexts[team_id])

    with ThreadPoolExecutor(max_workers=len(contexts)) as pool:
        return dict(zip(contexts, pool.map(solve, contexts)))
def lanes_by_team(admin, campaign_id: str) -> dict[str, list[dict]]:
    page = admin.get(f"/v1/campaigns/{campaign_id}/team-progress?limit=50")
    lanes: dict[str, list[dict]] = {}
    for team in page.get("teams", []):
        for match in team.get("matches", []):
            if match.get("role") == "blue":
                continue
            lanes.setdefault(team["id"], []).extend(match.get("lanes", []))
    return lanes


def placement_entries(admin, campaign_id: str) -> dict[str, dict]:
    entries = {}
    for row in admin.get(f"/v1/campaigns/{campaign_id}/assignments")["assignments"]:
        entries[row["assignment_id"]] = {
            "team_id": row["team_id"], "topology": row["topology_name"],
            "revision_id": row["scenario_revision_id"], "generation": row["generation"],
        }
    return entries


def archive_worker(stack, topology: str) -> str:
    """The worker whose disk holds this topology's committed archive.

    A switched-away environment no longer has a live topology, but its archive
    is still on the worker that ran it; find it there rather than in placement.
    """
    holders = []
    for worker in stack.lab.config.workers:
        directory = f"{GUEST_DATA}/campaigns/observations/{topology}"
        if stack.lab.guests[worker.name].text(
            f"sudo test -d {directory} && echo present", check=False
        ) == "present":
            holders.append(worker.name)
    assert len(holders) == 1, f"archive of {topology} is on {holders}"
    return holders[0]


def tunnel_probe(guest, wg_conf: Path, index: int, address: str) -> None:
    with NetworkNamespace(link_index=index, runner=guest.root_runner()) as namespace:
        rewrite_endpoint(wg_conf, namespace.host_ip)
        remote = f"/tmp/{wg_conf.name}"
        guest.write(remote, wg_conf.read_bytes())
        try:
            up = namespace.run(["wg-quick", "up", remote])
            assert up.returncode == 0, up.stderr
            assert http_status(namespace, address) == "200"
            assert "latest handshake" in namespace.run(["wg", "show"]).stdout
        finally:
            namespace.run(["wg-quick", "down", remote])
            guest.run(f"sudo rm -f {remote}", check=False)


def archive_prefix(guest, topology: str) -> list[str]:
    directory = f"{GUEST_DATA}/campaigns/observations/{topology}"
    return guest.text(
        f"sudo sh -c 'cat {directory}/events-*.jsonl' | python3 -c "
        "'import json,sys; [print(json.loads(line)[\"event_id\"]) for line in sys.stdin]'"
    ).split()


def apply_baseline(admin, publisher: str, campaign_id: str, entries: dict, solved: list[str]) -> tuple[str, str]:
    """Publish the environment-default deduction for every solved assignment
    and one objective override. Returns ``(assignment_id, objective_key)``."""
    client = APIClient(admin.base_url, HTTPTransport(cookie_opener()))
    for assignment_id in solved:
        entry = entries[assignment_id]
        client.post_bearer("/v1/scoring-adjustments", {
            "request_id": f"baseline-{assignment_id}",
            "assignment_id": assignment_id,
            "scenario_revision_id": entry["revision_id"],
            "generation": entry["generation"],
            "version": 1,
            "deduction_basis_points": B_BASELINE_BASIS_POINTS,
            "reason": "deployment baseline",
        }, publisher)

    def default_applied():
        snapshot = admin.get(f"/v1/campaigns/{campaign_id}/b-score/snapshot")
        targets = {target["assignment_id"]: target for target in snapshot.get("targets", [])}
        if any(targets.get(assignment, {}).get("applied_basis_points") != B_BASELINE_BASIS_POINTS
               for assignment in solved):
            return None
        return snapshot

    snapshot = wait_until("B baseline applied", default_applied, timeout=180, interval=3)
    override_target = next(
        (target for target in snapshot["targets"]
         if target.get("awards") and any(award.get("objective_key") for award in target["awards"])),
        None,
    )
    assert override_target is not None, snapshot
    objective = next(award["objective_key"] for award in override_target["awards"] if award.get("objective_key"))
    entry = entries[override_target["assignment_id"]]
    client.post_bearer("/v1/scoring-adjustments", {
        "request_id": f"objective-{override_target['assignment_id']}-{objective}",
        "assignment_id": override_target["assignment_id"],
        "scenario_revision_id": entry["revision_id"],
        "generation": entry["generation"],
        "objective_key": objective,
        "version": 1,
        "deduction_basis_points": 0,
        "reason": "deployment objective override",
    }, publisher)
    return override_target["assignment_id"], objective


def test_deployment_chain(platform, request) -> None:
    stack, endpoints, evidence = platform
    driver = os.environ.get("E2E_DEPLOY_DRIVER", "dsh")
    started = time.time_ns()
    admin = AdminSession().login(endpoints)
    cleanup = stack.cleanup_assertions()
    flow = CompetitionFlow(admin, Report(), load_fixture(FIXTURE),
                           scenario_root=ROOT / "campaigns/scenarios",
                           ready_timeout=900.0, absence_probe=cleanup.verify)
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()
    assert len(prepared.teams) == 3 and len(prepared.revision_ids) == len(SCENARIOS)
    evidence.passed("campaign_team_creation")

    worker_readiness(stack, evidence)

    team_ids = [team["team_id"] for team in prepared.teams]
    observer_of = observer_ring(admin, flow.campaign_id, team_ids)

    flow.open()
    flow.wait_ready()
    # Team login is only admitted once the campaign is open; the returned
    # session is the campaign/team-scoped credential used below.
    sessions = {team["team_id"]: team_session(endpoints, team["team_token"]) for team in prepared.teams}
    evidence.passed("scenario_import")

    with tempfile.TemporaryDirectory(prefix="sysfield-deploy-") as raw:
        results = solve_teams(driver, prepared, endpoints, Path(raw),
                              stack.stack.artifact_dir / "deploy-dsh",
                              stack, admin, flow.campaign_id)
        for team_id, result in results.items():
            assert result.solved, f"{team_id}: {result.error}"
            assert result.score > 0, team_id
        evidence.passed("reference_smoke" if driver == "reference" else "dsh_solve")

        lanes = lanes_by_team(admin, flow.campaign_id)
        entries = placement_entries(admin, flow.campaign_id)
        for team_id in team_ids:
            team_lanes = lanes.get(team_id, [])
            assert len(team_lanes) == len(SCENARIOS), team_id
            for lane in team_lanes:
                if driver == "dsh":
                    assert lane["solved"] == lane["total"] > 0, lane
                else:
                    assert lane["solved"] > 0, lane
                assert lane["foreign_submissions"] == 0, lane
        evidence.passed("multi_scenario_switch")
        if driver == "dsh":
            evidence.passed("flag_submission")

        # Exactly one active assignment per team; the others were switched away.
        for team_id in team_ids:
            me = [item for item in sessions[team_id].get("/v1/contestant/me")["assignments"]
                  if item.get("seat_role") != "blue"]
            active = [item for item in me if item.get("active")]
            assert len(active) == 1, (team_id, active)
            assert active[0]["outcome"] == "ready"
            last = max(lanes[team_id], key=lambda lane: lane["ordinal"])
            assert active[0]["assignment_id"] == last["assignment_id"]

        # The active environments are running on their recorded worker; the
        # switched-away generations no longer have containers there.
        active_topologies = {}
        for team_id in team_ids:
            last = max(lanes[team_id], key=lambda lane: lane["ordinal"])
            old = [lane for lane in lanes[team_id] if lane["assignment_id"] != last["assignment_id"]]
            entry = entries[last["assignment_id"]]
            entry["worker"] = stack.placement(entry["topology"])
            active_topologies.setdefault(entry["worker"], set()).add(entry["topology"])
            for lane in old:
                previous = entries[lane["assignment_id"]]

                def containers_gone(topology=previous["topology"]):
                    for worker in stack.lab.config.workers:
                        running = stack.lab.guests[worker.name].text(
                            "docker ps -a --format '{{.Label \"sysbox.topology\"}}'").split()
                        if topology in running:
                            return False
                    return True

                wait_until(f"switched-away {previous['topology']} released", containers_gone, timeout=300, interval=5)
        for worker in stack.lab.config.workers:
            running = {name for name in stack.lab.guests[worker.name].text(
                "docker ps --format '{{.Label \"sysbox.topology\"}}'").split() if name}
            assert running == active_topologies.get(worker.name, set()), (worker.name, running)
            evidence.worker(worker.name)["environment_placement"] = "passed"

        # A real tunnel to each active environment, in that worker's guest.
        for index, team_id in enumerate(team_ids):
            last = max(lanes[team_id], key=lambda lane: lane["ordinal"])
            entry = entries[last["assignment_id"]]
            package = prepare_package(endpoints, prepared.teams[index]["team_token"],
                                      Path(raw) / f"probe-{team_id}",
                                      assignment_id=last["assignment_id"], client=sessions[team_id])
            address = admin.get(f"/v1/assignments/{last['assignment_id']}")["topology"]["nodes"][0]["address"].split("/")[0]
            tunnel_probe(stack.lab.guests[entry["worker"]], package.wg_conf, index, address)
            evidence.worker(entry["worker"])["wireguard_handshake"] = "passed"

        # A board: every solver scores; positions follow the scores.
        a_scores = {}
        for team_id in team_ids:
            row = standing(admin, flow.campaign_id, team_id)
            assert row and row["score"] > 0, (team_id, row)
            a_scores[team_id] = row["score"]
        ordered = sorted(a_scores.values(), reverse=True)
        positions = [standing(admin, flow.campaign_id, team_id)["pos"] for team_id in team_ids]
        assert sorted(positions) == list(range(1, len(team_ids) + 1)), positions
        assert ordered == sorted(a_scores.values(), reverse=True)
        evidence.passed("a_leaderboard")

        # Blue path: the ring observer exports the committed archive; the red
        # team and the unrelated team are refused.
        solved_assignments = [lane["assignment_id"] for team_id in team_ids for lane in lanes[team_id]]
        for team_id in team_ids:
            first = min(lanes[team_id], key=lambda lane: lane["ordinal"])
            assignment_id = first["assignment_id"]
            observer = observer_of[team_id]
            unrelated = next(other for other in team_ids if other not in (team_id, observer))
            wait_until("archive export available",
                       lambda aid=assignment_id: export_status(sessions[observer], aid, generation=0) == 200,
                       timeout=180, interval=5)
            assert export_status(sessions[team_id], assignment_id, generation=0) == 403
            assert export_status(sessions[unrelated], assignment_id, generation=0) == 403
            exported, checkpoint = export_snapshot(sessions[observer], assignment_id, generation=0)
            assert checkpoint["complete"] and exported, assignment_id
            entry = entries[assignment_id]
            entry["worker"] = archive_worker(stack, entry["topology"])
            guest = stack.lab.guests[entry["worker"]]
            archived = archive_prefix(guest, entry["topology"])
            assert [frame["event_id"] for frame in exported] == archived[:len(exported)]
            evidence.worker(entry["worker"])["attributed_event"] = "passed"
        evidence.passed("blue_export")

        # Online read through the same blue credential.
        for team_id in team_ids:
            last = max(lanes[team_id], key=lambda lane: lane["ordinal"])
            observer = observer_of[team_id]

            def visible(aid=last["assignment_id"], client=sessions[observer]):
                streams = gateway_events(client, aid, started)["data"]["result"]
                return streams or None

            streams = wait_until("blue online read", visible, timeout=180, interval=5)
            assert all(stream["stream"]["topology"] == entries[last["assignment_id"]]["topology"]
                       for stream in streams)
        evidence.passed("observation_read")

        # B board: one environment-default deduction for every solved
        # assignment, plus one objective override. A is unchanged.
        now = datetime.now(timezone.utc)
        admin.post(f"/v1/campaigns/{flow.campaign_id}/b-score/config",
                   {"publisher": B_PUBLISHER, "accept_until": (now + timedelta(hours=8)).isoformat()})
        publisher = admin.post("/v1/credentials", {
            "name": B_PUBLISHER, "service": B_PUBLISHER, "campaign_id": flow.campaign_id,
            "scopes": ["scoring:adjustment:write"],
            "expires_at": (now + timedelta(hours=1)).isoformat()})["token"]
        override_assignment, override_objective = apply_baseline(
            admin, publisher, flow.campaign_id, entries, solved_assignments)

        def baseline_complete():
            snapshot = admin.get(f"/v1/campaigns/{flow.campaign_id}/b-score/snapshot")
            if len(snapshot.get("standings", [])) != len(team_ids):
                return None
            if any(target.get("status") != "current" for target in snapshot.get("targets", [])):
                return None
            override = [
                award for target in snapshot["targets"] if target["assignment_id"] == override_assignment
                for award in target.get("awards", []) if award.get("objective_key") == override_objective
            ]
            return snapshot if override and override[0]["applied_basis_points"] == 0 else None

        snapshot = wait_until("B objective override applied", baseline_complete, timeout=180, interval=3)
        for target in snapshot["targets"]:
            for award in target["awards"]:
                bps = 0 if (target["assignment_id"], award["objective_key"]) == (override_assignment, override_objective) else B_BASELINE_BASIS_POINTS
                assert award["applied_basis_points"] == bps, award
                expected = (award["base_score"] * (10000 - bps) + 5000) // 10000
                assert award["net_score"] == expected, award
        by_team = {}
        for target in snapshot["targets"]:
            by_team.setdefault(target["team_id"], {"base": 0, "net": 0})
            for award in target["awards"]:
                by_team[target["team_id"]]["base"] += award["base_score"]
                by_team[target["team_id"]]["net"] += award["net_score"]
        for row in snapshot["standings"]:
            expected = by_team.get(row["team_id"], {"base": 0, "net": 0})
            assert row["base_score"] == expected["base"], row
            assert row["score"] == expected["net"], row
            assert 0 < row["score"] < row["base_score"], row
        for team_id, score in a_scores.items():
            assert standing(admin, flow.campaign_id, team_id)["score"] == score, "the A board changed"
        evidence.passed("b_baseline")

    flow.archive()
    flow.wait_cleanup(timeout=300.0)
    assert admin.get(f"/v1/campaigns/{flow.campaign_id}")["state"] == "archived"
    evidence.passed("archive")
    result = cleanup.verify(flow.campaign_id)
    assert result.clean, result.residual()
    for worker in stack.lab.config.workers:
        guest = stack.lab.guests[worker.name]
        assert guest.text("docker network ls --filter name=sysbox- -q | wc -l") == "0"
        assert kernel_faults(guest) == 0
        evidence.worker(worker.name)["resource_cleanup"] = "passed"
    evidence.passed("cleanup_inventory")


def test_the_run_is_accepted(platform) -> None:
    _, _, evidence = platform
    driver = os.environ.get("E2E_DEPLOY_DRIVER", "dsh")
    checks = DEPLOY_CHECKS if driver == "dsh" else SMOKE_CHECKS
    assessment = assess(evidence.document(), platform_checks=checks)
    assert assessment["accepted"], assessment["issues"]
