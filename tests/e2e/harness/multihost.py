"""A control plane on this host whose execution hosts are remote workers.

The control plane runs the base stack without the ``access`` and ``observe``
tiers, so it runs no Sysbox of its own; every worker guest runs the worker
stack with a complete Sysbox. Setup follows the documented operator procedure
(docs/concepts/workers-and-placement.md) through the same CLI.
"""
from __future__ import annotations

import dataclasses
import json
import os
import secrets
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass
from pathlib import Path

from tests.e2e.harness.cleanup import CleanupAssertions, _count_rows
from tests.e2e.harness.stack import COMPOSE_FILE, PLATFORM_DIAGNOSTIC_SQL, ROOT, Endpoints, Stack
from tests.e2e.infrastructure.lab import LabConfig, LabWorker, WorkerLab

sys.path.insert(0, str(ROOT / "scripts"))
import worker_bundle  # noqa: E402

MULTIHOST_COMPOSE = ROOT / "tests/e2e/compose.multihost.yaml"
SYSBOX_PORT, GATEWAY_CONTROL_PORT, GATEWAY_DATA_PORT, INVENTORY_PORT, OBSERVATION_LINK_PORT = 39876, 39881, 39820, 39892, 39883
SYSBOX_DATABASE_IMAGE = "postgres:16-alpine"  # as named by the worker stack
GUEST_HOME = "/opt/sysfield"
GUEST_DATA = "/var/lib/sysfield-worker"  # the worker default, where the template mounts the observation disk
GUEST_ENV = f"{GUEST_HOME}/worker.env"


@dataclass(frozen=True)
class WorkerSecrets:
    control_token: str  # access gateway control API
    private_key: str  # access gateway data-plane identity
    link_token: str  # observation link, both directions
    sysbox_token: str  # this worker's own Sysbox API
    sysbox_db_password: str  # this worker's own Sysbox database

    @classmethod
    def generate(cls) -> "WorkerSecrets":
        return cls(secrets.token_hex(32), secrets.token_hex(32), secrets.token_hex(32), secrets.token_hex(24), secrets.token_hex(16))


def control_environment(lab: LabConfig, workers: dict[str, WorkerSecrets], *, backend_image: str, web_image: str,
                        web_host_addr: str = "127.0.0.1", worker_capacity: int = 0) -> dict[str, str]:
    """Settings of the control plane. ``worker_capacity`` is the most live environments the control plane places
    on one worker; 0 leaves admission to each worker's own CPU and memory check (the admission suite needs that).

    Placement picks the worker with the fewest environments and never moves a topology, while a worker admits by
    CPU. Without a capacity, heavy scenarios can all land on one worker that then refuses the last one for good.
    """
    if type(worker_capacity) is not int or worker_capacity < 0:
        raise ValueError("worker capacity must be a non-negative integer")
    gateways = {w.name: {"id": f"gateway-{w.name}", "url": f"http://{w.address}:{GATEWAY_CONTROL_PORT}",
                         "control_token": workers[w.name].control_token} for w in lab.workers}
    return {
        "COMPOSE_PROFILES": "",
        "SYSFIELD_IMAGE": backend_image, "SYSFIELD_WEB_IMAGE": web_image,
        # The deploy suite's dsh containers reach the control API through the
        # host gateway; keep the ephemeral control plane on an isolated host.
        "SYSFIELD_WEB_HOST_ADDR": web_host_addr,
        # The worker registry: one Sysbox per worker, reached on the management network.
        "SYSFIELD_SYSBOX_WORKERS_JSON": json.dumps({
            w.name: {"url": f"http://{w.address}:{SYSBOX_PORT}", "token": workers[w.name].sysbox_token,
                     **({"capacity": worker_capacity} if worker_capacity else {})} for w in lab.workers}),
        # Worker consumers reach the gateway's ingest on the management address.
        "SYSFIELD_GATEWAY_HOST_ADDR": lab.bridge_address,
        "SYSFIELD_OBSERVATION_WORKERS_JSON": json.dumps({
            w.name: {"url": f"http://{w.address}:{OBSERVATION_LINK_PORT}", "token": workers[w.name].link_token}
            for w in lab.workers}),
        "SYSFIELD_GATEWAYS_JSON": json.dumps(gateways),
        "SYSFIELD_SUBNET_INVENTORY_URLS": json.dumps(
            [f"http://{w.address}:{INVENTORY_PORT}/network-subnets" for w in lab.workers]),
    }


def worker_environment(worker: LabWorker, lab: LabConfig, secret: WorkerSecrets, *, sysbox_image: str,
                       backend_image: str, tetragon_image: str, observation_volume_id: str, gateway_port: int) -> str:
    values = {
        "COMPOSE_PROJECT_NAME": "sysfield-worker", "SYSFIELD_NODE_ROLE": "worker", "SYSFIELD_DATA_DIR": GUEST_DATA,
        "SYSBOX_IMAGE": sysbox_image, "SYSFIELD_IMAGE": backend_image, "SYSFIELD_TETRAGON_IMAGE": tetragon_image,
        # This worker's own Sysbox: its API on the management address, its database on loopback.
        "SYSBOX_AGENT_ID": worker.name, "SYSBOX_API_TOKEN": secret.sysbox_token,
        "SYSBOX_POSTGRES_PASSWORD": secret.sysbox_db_password, "SYSBOX_API_HOST_ADDR": worker.address,
        "SYSBOX_AGENT_API": f"http://{worker.address}:{SYSBOX_PORT}",
        "SYSFIELD_WG_CONTROL_TOKEN": secret.control_token, "SYSFIELD_WG_PRIVATE_KEY": secret.private_key,
        "SYSFIELD_WG_ENDPOINT": f"{worker.address}:{GATEWAY_DATA_PORT}",
        "SYSFIELD_WG_LISTEN_ADDR": f"{worker.address}:{GATEWAY_CONTROL_PORT}",
        "SYSFIELD_INVENTORY_HOST_ADDR": worker.address,
        "SYSFIELD_OBS_VOLUME_ID": observation_volume_id, "SYSFIELD_OBS_MAX_BYTES": str(4 << 30),
        "SYSFIELD_OBSERVATION_LINK_TOKEN": secret.link_token, "SYSFIELD_OBSERVATION_LINK_HOST_ADDR": worker.address,
        "SYSFIELD_OBSERVATION_INGEST_URL": f"http://{lab.bridge_address}:{gateway_port}/internal/observation-ingest",
    }
    return "".join(f"{key}={value}\n" for key, value in values.items())


def registration_by_cli() -> bool:
    """Register workers through `sysfield worker init` and the registry module instead of the harness's own secrets."""
    return os.environ.get("E2E_WORKER_REGISTRATION") == "cli"


class MultiHostStack:
    # Subclasses opt in: register through `worker init` and start each host with `worker up`.
    register_by_cli = False
    use_worker_up = False

    def __init__(self, lab: WorkerLab, artifact_dir: Path, *, web_host_addr: str = "127.0.0.1", worker_capacity: int = 0):
        self._worker_capacity = worker_capacity
        for name in ("SYSBOX_IMAGE", "E2E_OBSERVATION_SOURCE_IMAGE"):
            if not os.environ.get(name):
                raise ValueError(f"multi-host E2E requires an explicit {name}")
        self.lab = lab
        self.sysbox_image = os.environ["SYSBOX_IMAGE"]
        self.tetragon_image = os.environ["E2E_OBSERVATION_SOURCE_IMAGE"]
        self.stack = Stack.create(artifact_dir, profiles=())
        self.stack.compose_files = (COMPOSE_FILE, MULTIHOST_COMPOSE)
        self.backend_image = f"{self.stack.project}-backend:e2e"
        self.web_image = f"{self.stack.project}-web:e2e"
        self._workers = {worker.name: WorkerSecrets.generate() for worker in lab.config.workers}
        self.stack.extra_environment = control_environment(
            dataclasses.replace(lab.config, workers=lab.workers), self._workers, backend_image=self.backend_image, web_image=self.web_image,
            web_host_addr=web_host_addr, worker_capacity=worker_capacity)

    # ── lifecycle ───────────────────────────────────────

    def start(self) -> Endpoints:
        # Stack.start does this too, but this path does not go through it: a checkout made under umask 077 leaves
        # deploy/config at 0600 and Prometheus, Loki and Grafana crash-loop (2026-11-24, found only at the SLA stage).
        self.stack._check_mounted_configs()
        (self.stack.artifact_dir / "state").mkdir(parents=True, mode=0o700)
        self.stack._compose("build", "api", "web", "mock-uaaa")
        # Workers first: the control plane refuses to start until every registered Sysbox answers.
        for worker in self.lab.workers:
            self.bring_up_worker(worker)
        self.wait_agents_online()
        if self.register_by_cli or registration_by_cli():
            self._register_workers_by_cli()
        self.stack._compose("up", "-d", "--pull", "never", "--wait", "--wait-timeout", "240")
        return self.stack.endpoints()

    def bring_up_worker(self, worker) -> None:
        """Install and start one worker host: bundle, images, its environment, then Sysbox and the worker stack."""
        guest = self.lab.guests[worker.name]
        if getattr(self, "_bundle", None) is None:
            self._bundle = self._build_bundle()
        guest.run(f"sudo mkdir -p {GUEST_HOME} && sudo chown worker: {GUEST_HOME} && tar -xzf - -C {GUEST_HOME}", input=self._bundle)
        for image in (self.sysbox_image, SYSBOX_DATABASE_IMAGE, self.backend_image, self.tetragon_image,
                      *self.lab.config.preload_images):
            guest.load_image(image)
        if self.register_by_cli or registration_by_cli():
            self._init_worker_by_cli(worker, guest)
        else:
            guest.write(GUEST_ENV, worker_environment(
                worker, self.lab.config, self._workers[worker.name], sysbox_image=self.sysbox_image,
                backend_image=self.backend_image, tetragon_image=self.tetragon_image,
                observation_volume_id=self.lab.guest_record(worker.name)["observation_volume_id"],
                gateway_port=self.stack.ports["gateway"]).encode())
        if self.use_worker_up:
            # The simplified operator procedure: a read-only check, then one command on the host.
            if self.register_by_cli or registration_by_cli():
                guest.run(f"cd {GUEST_HOME} && ./sysfield worker preflight --env-file {GUEST_ENV} --project sysfield-worker --no-pull")
            guest.run(f"cd {GUEST_HOME} && ./sysfield worker up --env-file {GUEST_ENV} --project sysfield-worker --no-pull",
                      timeout=900)
            return
        # The single-host procedure, unchanged: nothing is exchanged with another host.
        compose = f"cd {GUEST_HOME} && python3 scripts/compose.py --env-file {GUEST_ENV} -- up -d --pull never --wait --wait-timeout 180"
        guest.run(f"cd {GUEST_HOME} && ./sysfield sysbox prepare --env-file {GUEST_ENV}")
        guest.run(f"{compose} sysbox-postgres sysbox-api", timeout=400)
        guest.run(f"cd {GUEST_HOME} && ./sysfield sysbox enroll --env-file {GUEST_ENV}")
        guest.run(compose, timeout=400)

    def _build_bundle(self) -> bytes:
        """The archive an operator gets from `./sysfield worker bundle`: the tool plus release.json, which carries the
        images and the gateway address so `worker init` does not need them typed. Built through the same functions."""
        import worker_cli
        release = worker_bundle.release_manifest(
            control_url=f"http://{self.lab.config.bridge_address}:{self.stack.ports['gateway']}",
            backend_image=self.backend_image, sysbox_image=self.sysbox_image, observation_image=self.tetragon_image,
            release=worker_cli.source_release())
        return worker_bundle.build(release)

    # ── registration through the operator commands (E2E_WORKER_REGISTRATION=cli) ──
    # `sysfield worker init` runs on each guest; its join file is the only thing carried to the control plane,
    # where `worker_registry` (the logic behind `sysfield worker add`) renders the four variables. Written to
    # replace the harness's private knowledge of every secret; it has not been run against a real lab yet.

    def _init_worker_by_cli(self, worker, guest) -> None:
        join = f"{GUEST_HOME}/worker.join.json"
        guest.run(f"cd {GUEST_HOME} && rm -f {GUEST_ENV} {join} && ./sysfield worker init {worker.name} "
                  f"--advertise {worker.address} "
                  f"--obs-volume-id {self.lab.guest_record(worker.name)['observation_volume_id']} "
                  f"--data-dir {GUEST_DATA} --project sysfield-worker --env-out {GUEST_ENV} --join-out {join}")
        record = json.loads(guest.run(f"cat {join}").stdout)
        self._joins = getattr(self, "_joins", {})
        self._joins[worker.name] = record
        # The harness's own Sysbox calls (self.sysbox) use the token the worker generated.
        old = self._workers[worker.name]
        self._workers[worker.name] = WorkerSecrets(old.control_token, old.private_key, old.link_token,
                                                    record["sysbox"]["token"], old.sysbox_db_password)

    def _register_workers_by_cli(self) -> None:
        import worker_registry
        registry = worker_registry.empty()
        for name in sorted(self._joins):
            worker_registry.add(registry, dict(self._joins[name]))
            if self._worker_capacity:
                worker_registry.set_capacity(registry, name, self._worker_capacity)
        self.stack.extra_environment = {**self.stack.extra_environment, **worker_registry.render(registry)}

    def stop(self) -> None:
        if os.environ.get("E2E_KEEP_STACK") == "1":
            print(f"E2E_KEEP_STACK=1: retaining project {self.stack.project} and run {self.lab.run_id}", flush=True)
            return
        self.stack._compose("down", "--volumes", "--remove-orphans", check=False)
        state = self.stack.artifact_dir / "state"
        if state.is_dir():
            # Created by this run's containers as root; removed the same way.
            subprocess.run(["docker", "run", "--rm", "--network", "none", "--entrypoint", "find", "-v",
                            f"{state}:/target", self.sysbox_image, "/target", "-mindepth", "1", "-delete"], check=False)
        subprocess.run(["docker", "image", "rm", self.backend_image, self.web_image], check=False, capture_output=True)

    def capture_diagnostics(self) -> None:
        """Never raises: a failed capture must not hide the test failure."""
        self.stack.capture_diagnostics()
        for name, guest in self.lab.guests.items():
            try:
                logs = guest.run("for c in $(docker ps -a --format '{{.Names}}'); do echo \"== $c\"; "
                                 "docker logs --tail 2000 $c 2>&1; done; echo '== dmesg'; sudo dmesg | tail -60",
                                 check=False, timeout=60)
                (self.stack.artifact_dir / "diagnostics" / f"{name}.log").write_bytes(logs.stdout)
            except Exception:  # noqa: BLE001 - diagnostics must not mask the failure
                pass

    def capture_live_evidence(self, label: str, campaign_id: str) -> Path:
        """Snapshot what the workers hold *now*, before cleanup destroys it.

        ``capture_diagnostics`` runs after the test's cleanup finalizer has
        archived the campaign, so a topology that failed to converge is already
        gone by then. Call this at the moment of failure. It records the
        platform database, each worker's own Sysbox view of this campaign's
        topologies and the worker container logs with timestamps. It never
        raises, and each section keeps its own error.
        """
        target = self.stack.artifact_dir / "diagnostics" / f"live-{label}"
        target.mkdir(parents=True, exist_ok=True, mode=0o700)
        try:
            self.stack._capture_sql(target / "platform-postgres.sql", "postgres", "sysfield", PLATFORM_DIAGNOSTIC_SQL)
        except Exception as error:  # noqa: BLE001 - see docstring
            (target / "platform-postgres.error").write_text(str(error), encoding="utf-8")
        for worker in self.lab.workers:
            lines: list[str] = []
            try:
                for name in self.topologies(worker.name, f"cf-{campaign_id}-"):
                    try:
                        lines.append(json.dumps(self.sysbox(worker.name, f"/v1/topologies/{urllib.parse.quote(name)}"),
                                                ensure_ascii=False, indent=2))
                    except Exception as error:  # noqa: BLE001
                        lines.append(json.dumps({"topology": name, "error": str(error)}))
            except Exception as error:  # noqa: BLE001
                lines.append(json.dumps({"worker": worker.name, "error": str(error)}))
            (target / f"{worker.name}-topologies.jsonl").write_text("\n".join(lines) + "\n", encoding="utf-8")
            try:
                logs = self.lab.guests[worker.name].run(
                    "for c in $(docker ps -a --format '{{.Names}}'); do echo \"== $c\"; "
                    "docker logs --timestamps --tail 3000 $c 2>&1; done; echo '== dmesg'; sudo dmesg | tail -100",
                    check=False, timeout=90)
                (target / f"{worker.name}.log").write_bytes(logs.stdout)
            except Exception as error:  # noqa: BLE001
                (target / f"{worker.name}-log.error").write_text(str(error), encoding="utf-8")
        return target

    # ── each worker's own Sysbox, on the management address ────────────

    def sysbox(self, worker: str, path: str):
        address = next(w.address for w in self.lab.workers if w.name == worker)
        request = urllib.request.Request(
            f"http://{address}:{SYSBOX_PORT}{path}", headers={"Authorization": "Bearer " + self._workers[worker].sysbox_token})
        with urllib.request.urlopen(request, timeout=10) as response:
            return json.load(response)

    def agent(self, worker: str) -> dict:
        """The one agent a worker's Sysbox knows: its own."""
        listed = self.sysbox(worker, "/v1/agents")
        listed = listed if isinstance(listed, list) else listed.get("agents", [])
        assert [agent["id"] for agent in listed] == [worker], listed
        return listed[0]

    def topologies(self, worker: str, prefix: str) -> list[str]:
        listed = self.sysbox(worker, f"/v1/topologies?prefix={prefix}").get("topologies", [])
        return [item["name"] for item in listed if item.get("name", "").startswith(prefix)]

    def placement(self, topology: str) -> str:
        """The worker whose Sysbox holds the topology, as the workers themselves report it."""
        holders = [w.name for w in self.lab.workers if topology in self.topologies(w.name, topology)]
        assert len(holders) == 1, f"{topology} is held by {holders}"
        return holders[0]

    def cleanup_assertions(self) -> CleanupAssertions:
        """The post-archive invariants, with topologies and containers counted on every worker."""
        def topologies(campaign_id: str) -> list[str]:
            return [f"{w.name}:{name}" for w in self.lab.workers for name in self.topologies(w.name, f"cf-{campaign_id}-")]

        def containers(campaign_id: str) -> list[str]:
            prefix = f"cf-{campaign_id}-"
            found = []
            for name, guest in self.lab.guests.items():
                listing = guest.text("docker ps -a --format '{{.Names}}\t{{.Label \"sysbox.topology\"}}'")
                found += [f"{name}:{line.split(chr(9))[0]}" for line in listing.splitlines()
                          if line.partition("\t")[2].startswith(prefix)]
            return found

        return CleanupAssertions(topologies, containers, lambda kind, cid: _count_rows(self.stack.project, kind, cid))

    def wait_agents_online(self, *, timeout: float = 120) -> None:
        deadline = time.monotonic() + timeout
        while True:
            pending = []
            for worker in self.lab.workers:
                try:
                    if self.agent(worker.name).get("status") != "online":
                        pending.append(worker.name)
                except (urllib.error.URLError, OSError, ValueError, AssertionError):
                    pending.append(worker.name)
            if not pending:
                return
            if time.monotonic() >= deadline:
                raise RuntimeError(f"agents not online on {pending}")
            time.sleep(2)
