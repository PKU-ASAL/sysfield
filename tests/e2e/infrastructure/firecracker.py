"""Firecracker worker provider for multi-host E2E.

One guest per worker. Host effects (processes, taps, disks) go through the
injected adapters in ``firecracker_host`` so ownership rules are testable
without KVM. Registered service identities are never copied between guests.
"""
from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
from typing import Mapping, Protocol
import json
import os
import re
import secrets

from tests.e2e.infrastructure.workers import WorkerProvider, WorkerSpec, WorkerState

RUN_ID = re.compile(r"e2e-worker-[a-f0-9]{12}")
WORKER_NAME = re.compile(r"worker-[a-z0-9-]{1,40}")
BOOT_ARGS = "console=ttyS0 reboot=k panic=1 pci=off root=/dev/vda rw init=/sbin/init"


@dataclass(frozen=True)
class ProcessIdentity:
    """A PID alone is reusable; the kernel start time pins one process."""
    pid: int
    start_ticks: int


class Launcher(Protocol):
    def start(self, binary: Path, config: Path, console: Path) -> ProcessIdentity: ...
    def owns(self, process: ProcessIdentity, config: Path) -> bool: ...
    def stop(self, process: ProcessIdentity, config: Path) -> None: ...


class GuestDisks(Protocol):
    def build(self, directory: Path, spec: WorkerSpec, identity: str) -> tuple[Path, Path]: ...


class TapInspector(Protocol):
    def verify(self, tap: str, bridge: str) -> None: ...


class FirecrackerProvider(WorkerProvider):
    """Boots one Firecracker guest per worker inside ``run_root/<run>/<worker>``.

    Everything it later stops or deletes is something it created in that
    directory and recorded in ``owner.json``. Taps and the bridge belong to the
    operator: they are checked, never created or removed.
    """

    def __init__(self, *, artifacts: Mapping[str, Mapping[str, str]], run_root: Path, taps: Mapping[str, str],
                 bridge: str, netmask: str, launcher: Launcher, disks: GuestDisks, network: TapInspector):
        self.artifacts, self.run_root, self.taps = artifacts, Path(run_root), dict(taps)
        self.bridge, self.netmask = bridge, netmask
        self.launcher, self.disks, self.network = launcher, disks, network

    def provision(self, run_id: str, spec: WorkerSpec) -> WorkerState:
        directory = self._directory(run_id, spec.name)
        tap = self.taps.get(spec.name)
        if not tap:
            raise RuntimeError(f"no tap is assigned to {spec.name}")
        self.network.verify(tap, self.bridge)
        directory.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        try:
            directory.mkdir(mode=0o700)
        except FileExistsError:
            raise RuntimeError(f"worker directory already exists; refusing to adopt {spec.name}") from None

        config = directory / "firecracker.json"
        record = {"schema_version": 1, "run_id": run_id, "name": spec.name, "endpoint": spec.endpoint,
                  "identity": secrets.token_hex(16), "pid": None, "start_ticks": None, "config": str(config),
                  "root_disk": None, "observation_disk": None, "tap": tap, "stage": "starting"}
        process = None
        try:
            root, observation = self.disks.build(directory, spec, record["identity"])
            record.update(root_disk=str(root), observation_disk=str(observation))
            _write_private(config, {
                "boot-source": {
                    "kernel_image_path": self.artifacts["kernel"]["path"],
                    "boot_args": f"{BOOT_ARGS} ip={spec.endpoint}:::{self.netmask}:{spec.name}:eth0:off"},
                "drives": [
                    {"drive_id": "rootfs", "path_on_host": str(root), "is_root_device": True, "is_read_only": False},
                    {"drive_id": "observation", "path_on_host": str(observation), "is_root_device": False,
                     "is_read_only": False}],
                "machine-config": {"vcpu_count": spec.vcpu, "mem_size_mib": spec.memory_mib},
                "network-interfaces": [{"iface_id": "eth0", "guest_mac": spec.mac, "host_dev_name": tap}]})
            _write_private(directory / "owner.json", record)
            process = self.launcher.start(Path(self.artifacts["firecracker"]["path"]), config, directory / "console.log")
            record.update(pid=process.pid, start_ticks=process.start_ticks, stage="running")
            _write_private(directory / "owner.json", record)
        except BaseException:
            if process is not None and self.launcher.owns(process, config):
                self.launcher.stop(process, config)
            self._remove_disks(directory, record)
            record["stage"] = "failed"
            _write_private(directory / "owner.json", record)
            raise
        return WorkerState(run_id, spec.name, spec.endpoint, record["identity"])

    def inspect(self, expected: WorkerState) -> WorkerState:
        record = self._owned_record(expected)
        return WorkerState(record["run_id"], record["name"], record["endpoint"], record["identity"])

    def destroy(self, expected: WorkerState) -> None:
        record = self._owned_record(expected)
        directory = self._directory(expected.run_id, expected.name)
        if record["pid"] is not None:
            process, config = ProcessIdentity(record["pid"], record["start_ticks"]), directory / "firecracker.json"
            # A recycled PID or a guest that already powered off is not ours to signal.
            if self.launcher.owns(process, config):
                self.launcher.stop(process, config)
        self._remove_disks(directory, record)
        record["stage"] = "destroyed"
        _write_private(directory / "owner.json", record)

    def _directory(self, run_id: str, name: str) -> Path:
        if not RUN_ID.fullmatch(run_id) or not WORKER_NAME.fullmatch(name):
            raise ValueError("invalid worker run ID or name")
        return self.run_root / run_id / name

    def _owned_record(self, expected: WorkerState) -> dict:
        path = self._directory(expected.run_id, expected.name) / "owner.json"
        try:
            record = json.loads(path.read_text())
            matches = all(record[key] == getattr(expected, key) for key in ("run_id", "name", "endpoint", "identity"))
        except (OSError, ValueError, KeyError, TypeError):
            matches = False
        if not matches:
            raise RuntimeError("worker ownership cannot be confirmed from its run record")
        return record

    @staticmethod
    def _remove_disks(directory: Path, record: dict) -> None:
        for key in ("root_disk", "observation_disk"):
            if record.get(key) and Path(record[key]).parent == directory:
                Path(record[key]).unlink(missing_ok=True)


def _write_private(path: Path, value: dict) -> None:
    temporary = path.with_name(path.name + ".tmp")
    with os.fdopen(os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as stream:
        json.dump(value, stream, indent=2)
        stream.flush()
        os.fsync(stream.fileno())
    os.replace(temporary, path)


def _write_private(path: Path, value: dict) -> None:
    temporary = path.with_name(path.name + ".tmp")
    with os.fdopen(os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as stream:
        json.dump(value, stream, indent=2)
        stream.flush()
        os.fsync(stream.fileno())
    os.replace(temporary, path)


@dataclass(frozen=True)
class FirecrackerPlanProvider(WorkerProvider):
    inventory: dict

    @classmethod
    def from_file(cls, path: Path) -> "FirecrackerPlanProvider":
        return cls(json.loads(path.read_text()))

    def provision(self, run_id: str, spec: WorkerSpec) -> WorkerState:
        raise RuntimeError("Firecracker worker VM start is not implemented until an approved worker template is available")

    def inspect(self, expected: WorkerState) -> WorkerState:
        raise RuntimeError("Firecracker worker VM inspection requires a running approved worker")

    def destroy(self, expected: WorkerState) -> None:
        raise RuntimeError("Firecracker worker VM destruction requires an owned running worker")
