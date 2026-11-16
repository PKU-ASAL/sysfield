"""A control plane on this host whose execution hosts are remote workers.

The control plane runs the base stack without the ``access`` and ``observe``
tiers; every worker guest runs the worker stack. Setup follows the documented
operator procedure (docs/distributed-runtime.md) through the same CLI.
"""
from __future__ import annotations

import json
import os
import secrets
import subprocess
import sys
import time
import urllib.error
import urllib.request
from dataclasses import dataclass
from pathlib import Path

from tests.e2e.harness.cleanup import CleanupAssertions, _count_rows
from tests.e2e.harness.stack import COMPOSE_FILE, E2E_ENV, ROOT, Endpoints, Stack
from tests.e2e.infrastructure.lab import LabConfig, LabWorker, WorkerLab

sys.path.insert(0, str(ROOT / "scripts"))
import worker_bundle  # noqa: E402

MULTIHOST_COMPOSE = ROOT / "tests/e2e/compose.multihost.yaml"
GATEWAY_CONTROL_PORT, GATEWAY_DATA_PORT, INVENTORY_PORT, OBSERVATION_LINK_PORT = 39881, 39820, 39892, 39883
GUEST_HOME = "/opt/sysfield"
GUEST_DATA = "/var/lib/sysfield"
GUEST_ENV = f"{GUEST_HOME}/worker.env"


@dataclass(frozen=True)
class WorkerSecrets:
    control_token: str  # access gateway control API
    private_key: str  # access gateway data-plane identity
    link_token: str  # observation link, both directions

    @classmethod
    def generate(cls) -> "WorkerSecrets":
        return cls(secrets.token_hex(32), secrets.token_hex(32), secrets.token_hex(32))


def control_environment(lab: LabConfig, workers: dict[str, WorkerSecrets], *, backend_image: str, web_image: str,
                        sysbox_token: str, sysbox_db_password: str) -> dict[str, str]:
    gateways = {w.name: {"id": f"gateway-{w.name}", "url": f"http://{w.address}:{GATEWAY_CONTROL_PORT}",
                         "control_token": workers[w.name].control_token} for w in lab.workers}
    return {
        "COMPOSE_PROFILES": "",
        "SYSFIELD_IMAGE": backend_image, "SYSFIELD_WEB_IMAGE": web_image,
        "SYSBOX_API_TOKEN": sysbox_token, "SYSBOX_POSTGRES_PASSWORD": sysbox_db_password,
        "SYSBOX_API_HOST_ADDR": lab.bridge_address, "SYSBOX_POSTGRES_HOST_ADDR": lab.bridge_address,
        # Worker consumers reach the gateway's ingest on the management address.
        "SYSFIELD_GATEWAY_HOST_ADDR": lab.bridge_address,
        "SYSFIELD_OBSERVATION_WORKERS_JSON": json.dumps({
            w.name: {"url": f"http://{w.address}:{OBSERVATION_LINK_PORT}", "token": workers[w.name].link_token}
            for w in lab.workers}),
        "SYSBOX_WORKER_AGENT_IDS": ",".join(w.name for w in lab.workers),
        "SYSFIELD_GATEWAYS_JSON": json.dumps(gateways),
        "SYSFIELD_SUBNET_INVENTORY_URLS": json.dumps(
            [f"http://{w.address}:{INVENTORY_PORT}/network-subnets" for w in lab.workers]),
    }


def worker_environment(worker: LabWorker, lab: LabConfig, secret: WorkerSecrets, *, sysbox_image: str,
                       backend_image: str, tetragon_image: str, sysbox_api_port: int, sysbox_db_port: int,
                       sysbox_db_password: str, observation_volume_id: str, gateway_port: int) -> str:
    backend = (f"postgres://sysbox:{sysbox_db_password}@{lab.bridge_address}:{sysbox_db_port}/sysbox"
               "?sslmode=disable&topology={topology}")
    values = {
        "COMPOSE_PROJECT_NAME": "sysfield-worker", "SYSFIELD_NODE_ROLE": "worker", "SYSFIELD_DATA_DIR": GUEST_DATA,
        "SYSBOX_IMAGE": sysbox_image, "SYSFIELD_IMAGE": backend_image, "SYSFIELD_TETRAGON_IMAGE": tetragon_image,
        "SYSBOX_AGENT_ID": worker.name, "SYSBOX_AGENT_API": f"http://{lab.bridge_address}:{sysbox_api_port}",
        "SYSBOX_AGENT_STATE_BACKEND": backend,
        "SYSFIELD_WG_CONTROL_TOKEN": secret.control_token, "SYSFIELD_WG_PRIVATE_KEY": secret.private_key,
        "SYSFIELD_WG_ENDPOINT": f"{worker.address}:{GATEWAY_DATA_PORT}",
        "SYSFIELD_WG_LISTEN_ADDR": f"{worker.address}:{GATEWAY_CONTROL_PORT}",
        "SYSFIELD_INVENTORY_HOST_ADDR": worker.address,
        "SYSFIELD_OBS_VOLUME_ID": observation_volume_id, "SYSFIELD_OBS_MAX_BYTES": str(4 << 30),
        "SYSFIELD_OBSERVATION_LINK_TOKEN": secret.link_token, "SYSFIELD_OBSERVATION_LINK_HOST_ADDR": worker.address,
        "SYSFIELD_OBSERVATION_INGEST_URL": f"http://{lab.bridge_address}:{gateway_port}/internal/observation-ingest",
    }
    return "".join(f"{key}={value}\n" for key, value in values.items())


class MultiHostStack:
    def __init__(self, lab: WorkerLab, artifact_dir: Path):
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
        self._sysbox_token = secrets.token_hex(24)
        self._sysbox_db_password = secrets.token_hex(16)
        self._workers = {worker.name: WorkerSecrets.generate() for worker in lab.config.workers}
        self.stack.extra_environment = control_environment(
            lab.config, self._workers, backend_image=self.backend_image, web_image=self.web_image,
            sysbox_token=self._sysbox_token, sysbox_db_password=self._sysbox_db_password)

    # ── lifecycle ───────────────────────────────────────

    def start(self) -> Endpoints:
        state = self.stack.artifact_dir / "state"
        state.mkdir(parents=True, mode=0o700)
        self.stack._compose("build", "api", "web", "mock-uaaa")
        # Workers are declared but not trusted yet: this generates the issuer key
        # and withholds the API configuration, exiting non-zero by design.
        self._setup("prepare", check=False)
        issuer = self._read_private(state / "sysbox-security/worker", "issuer.pub")
        bundle = worker_bundle.build()
        for worker in self.lab.config.workers:
            guest = self.lab.guests[worker.name]
            guest.run(f"sudo mkdir -p {GUEST_HOME} && sudo chown worker: {GUEST_HOME} && tar -xzf - -C {GUEST_HOME}", input=bundle)
            for image in (self.sysbox_image, self.backend_image, self.tetragon_image, *self.lab.config.preload_images):
                guest.load_image(image)
            guest.write(GUEST_ENV, worker_environment(
                worker, self.lab.config, self._workers[worker.name], sysbox_image=self.sysbox_image,
                backend_image=self.backend_image, tetragon_image=self.tetragon_image,
                sysbox_api_port=self.stack.ports["sysbox"], sysbox_db_port=self.stack.ports["sysbox_postgres"],
                sysbox_db_password=self._sysbox_db_password,
                observation_volume_id=self.lab.guest_record(worker.name)["observation_volume_id"],
                gateway_port=self.stack.ports["gateway"]).encode())
            guest.write(f"{GUEST_HOME}/issuer.pub", issuer)
            guest.run(f"cd {GUEST_HOME} && ./sysfield sysbox prepare --issuer-public-key issuer.pub --env-file {GUEST_ENV}")
            host_key = self.stack.artifact_dir / f"{worker.name}-host.pub"
            host_key.write_bytes(guest.run(f"sudo cat {GUEST_DATA}/sysbox-security/worker/host.pub").stdout)
            self._setup("trust-worker", "--agent-id", worker.name, "--host-public-key", str(host_key))
        self._setup("prepare")
        self.stack._compose("up", "-d", "--pull", "never", "--wait", "--wait-timeout", "240")
        for worker in self.lab.config.workers:
            guest = self.lab.guests[worker.name]
            # The registration token is handed over once on stdin and never stored on the worker.
            guest.run(f"read -r SYSBOX_API_TOKEN; export SYSBOX_API_TOKEN; cd {GUEST_HOME} && "
                      f"./sysfield sysbox enroll --env-file {GUEST_ENV}", input=(self._sysbox_token + "\n").encode())
            guest.run(f"cd {GUEST_HOME} && python3 scripts/compose.py --env-file {GUEST_ENV} -- "
                      "up -d --pull never --wait --wait-timeout 180", timeout=400)
        self.wait_agents_online()
        return self.stack.endpoints()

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
                                 "docker logs --tail 200 $c 2>&1; done; echo '== dmesg'; sudo dmesg | tail -60",
                                 check=False, timeout=60)
                (self.stack.artifact_dir / "diagnostics" / f"{name}.log").write_bytes(logs.stdout)
            except Exception:  # noqa: BLE001 - diagnostics must not mask the failure
                pass

    # ── Sysbox API on the management address ────────────

    def sysbox(self, path: str):
        request = urllib.request.Request(
            f"http://{self.lab.config.bridge_address}:{self.stack.ports['sysbox']}{path}",
            headers={"Authorization": "Bearer " + self._sysbox_token})
        with urllib.request.urlopen(request, timeout=10) as response:
            return json.load(response)

    def agents(self) -> dict[str, dict]:
        listed = self.sysbox("/v1/agents")
        listed = listed if isinstance(listed, list) else listed.get("agents", [])
        return {agent["id"]: agent for agent in listed}

    def placement(self, topology: str) -> str:
        return self.sysbox(f"/v1/topologies/{topology}/placement")["agent_id"]

    def cleanup_assertions(self) -> CleanupAssertions:
        """The post-archive invariants, with containers counted on every worker."""
        def topologies(campaign_id: str) -> list[str]:
            prefix = f"cf-{campaign_id}-"
            listed = self.sysbox(f"/v1/topologies?prefix={prefix}").get("topologies", [])
            return [item["name"] for item in listed if item.get("name", "").startswith(prefix)]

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
        expected = {worker.name for worker in self.lab.config.workers}
        deadline = time.monotonic() + timeout
        while True:
            try:
                online = {name for name, agent in self.agents().items() if agent.get("status") == "online"}
            except (urllib.error.URLError, OSError, ValueError):
                online = set()
            if online == expected:
                return
            if time.monotonic() >= deadline:
                raise RuntimeError(f"agents online {sorted(online)}, expected {sorted(expected)}")
            time.sleep(2)

    # ── helpers ─────────────────────────────────────────

    def _setup(self, *args: str, check: bool = True) -> None:
        subprocess.run([sys.executable, str(ROOT / "scripts/sysbox_setup.py"), *args, "--env-file", str(E2E_ENV)],
                       cwd=ROOT, env=self.stack.environment(), check=check, stdout=subprocess.DEVNULL)

    def _read_private(self, directory: Path, name: str) -> bytes:
        """Read one file from a directory the control plane's containers created as root."""
        return subprocess.run(["docker", "run", "--rm", "--network", "none", "--entrypoint", "cat", "-v",
                               f"{directory}:/source:ro", self.sysbox_image, f"/source/{name}"],
                              check=True, capture_output=True).stdout
