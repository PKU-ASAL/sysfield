"""A worker lab: Firecracker guests on an operator-prepared management bridge.

The lab description is a private JSON file (see tests/e2e/env/worker-lab.example.json).
Artifacts are identified by digest and verified before anything is started.
"""
from __future__ import annotations

import json
import secrets
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path

from tests.e2e.infrastructure.firecracker import FirecrackerProvider
from tests.e2e.infrastructure.firecracker_host import DebugfsGuestDisks, IpTapInspector, LocalLauncher
from tests.e2e.infrastructure.guest import GuestShell
from tests.e2e.infrastructure.workers import WorkerCluster, WorkerSpec, validate_specs

ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / "scripts"))
import worker_vm_plan  # noqa: E402  (artifact digest verification)

ROOT_DISK_BYTES = 16 << 30
OBSERVATION_DISK_BYTES = 8 << 30


@dataclass(frozen=True)
class LabWorker:
    name: str
    address: str
    mac: str
    tap: str
    vcpu: int
    memory_mib: int


@dataclass(frozen=True)
class LabConfig:
    run_root: Path
    artifacts: dict
    bridge: str
    bridge_address: str
    netmask: str
    workers: tuple[LabWorker, ...]
    preload_images: tuple[str, ...]
    deferred: tuple[str, ...] = ()  # declared workers whose host is booted later, mid-run

    @classmethod
    def load(cls, path: Path) -> "LabConfig":
        try:
            raw = json.loads(Path(path).read_text())
            worker_vm_plan.fields({k: v for k, v in raw.items() if k not in ("preload_images", "deferred")},
                                  ("schema_version", "run_root", "artifacts", "network", "workers"))
            if raw["schema_version"] != 1:
                raise ValueError("unsupported worker lab schema version")
            worker_vm_plan.fields(raw["network"], ("bridge", "address", "netmask"))
            worker_vm_plan.fields(raw["artifacts"], ("firecracker", "kernel", "rootfs"))
            workers = tuple(LabWorker(**worker) for worker in raw["workers"])
            images = tuple(raw.get("preload_images", ()))
            deferred = tuple(raw.get("deferred", ()))
        except (TypeError, KeyError, OSError) as error:
            raise ValueError("invalid worker lab configuration") from error
        run_root = Path(raw["run_root"])
        if not run_root.is_absolute() or not run_root.is_dir() or run_root.is_symlink():
            raise ValueError("run_root must be an existing absolute directory")
        if len({worker.tap for worker in workers}) != len(workers):
            raise ValueError("each worker needs its own tap")
        if not all(isinstance(image, str) and image for image in images):
            raise ValueError("preload_images must be image references")
        artifacts = {name: worker_vm_plan.artifact(value) for name, value in raw["artifacts"].items()}
        config = cls(run_root, artifacts, raw["network"]["bridge"], raw["network"]["address"],
                     raw["network"]["netmask"], workers, images, deferred)
        if not set(deferred) <= {worker.name for worker in workers} or len(deferred) == len(workers):
            raise ValueError("deferred must name declared workers and leave at least one to start with")
        validate_specs(config.specs())
        return config

    @property
    def taps(self) -> dict[str, str]:
        return {worker.name: worker.tap for worker in self.workers}

    def specs(self) -> list[WorkerSpec]:
        return [WorkerSpec(w.name, w.address, w.mac, w.vcpu, w.memory_mib) for w in self.workers]


class WorkerLab:
    """Boots the configured guests for one run and destroys them afterwards."""

    def __init__(self, config: LabConfig):
        self.config = config
        self.run_id = "e2e-worker-" + secrets.token_hex(6)
        self.run_dir = config.run_root / self.run_id
        self.guests: dict[str, GuestShell] = {}
        self._cluster: WorkerCluster | None = None
        self._key: Path | None = None

    @property
    def workers(self) -> tuple[LabWorker, ...]:
        """The workers whose guests are running now (a deferred worker joins this list when it is booted)."""
        return tuple(worker for worker in self.config.workers if worker.name in self.guests)

    def __enter__(self) -> "WorkerLab":
        self.run_dir.mkdir(mode=0o700)
        key = self.run_dir / "management_key"
        subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", self.run_id, "-f", str(key)], check=True)
        provider = FirecrackerProvider(
            artifacts=self.config.artifacts, run_root=self.config.run_root, taps=self.config.taps,
            bridge=self.config.bridge, netmask=self.config.netmask, launcher=LocalLauncher(settle_seconds=2.0),
            disks=DebugfsGuestDisks(template=Path(self.config.artifacts["rootfs"]["path"]),
                                    public_key=key.with_suffix(".pub").read_text(),
                                    root_bytes=ROOT_DISK_BYTES, observation_bytes=OBSERVATION_DISK_BYTES),
            network=IpTapInspector())
        self._key = key
        self._cluster = WorkerCluster(provider, self.run_id, self.config.specs(), deferred=self.config.deferred)
        try:
            states = self._cluster.__enter__()
            known_hosts = self.run_dir / "known_hosts"
            known_hosts.write_text("".join(
                f"{state.endpoint} {self.guest_record(state.name)['ssh_host_public_key']}\n" for state in states))
            self.guests = {state.name: GuestShell(state.endpoint, key, known_hosts) for state in states}
            for guest in self.guests.values():
                guest.wait()
        except BaseException as error:
            self.__exit__(type(error), error, error.__traceback__)
            raise
        return self

    def boot(self, name: str) -> GuestShell:
        """Start a deferred worker's guest, as a host that is racked and powered on during the competition."""
        if name not in self.config.deferred or name in self.guests:
            raise ValueError(f"{name} is not a deferred worker waiting to be booted")
        state = self._cluster.add(name)
        known_hosts = self.run_dir / "known_hosts"
        with known_hosts.open("a") as handle:
            handle.write(f"{state.endpoint} {self.guest_record(name)['ssh_host_public_key']}\n")
        guest = GuestShell(state.endpoint, self._key, known_hosts)
        guest.wait()
        self.guests[name] = guest
        return guest

    def guest_record(self, name: str) -> dict:
        return json.loads((self.run_dir / name / "guest.json").read_text())

    def __exit__(self, exc_type, exc, traceback) -> bool:
        try:
            if self._cluster is not None:
                self._cluster.__exit__(exc_type, exc, traceback)
        finally:
            # The private key is useless once its guests are gone.
            (self.run_dir / "management_key").unlink(missing_ok=True)
        return False
