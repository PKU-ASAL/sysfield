"""Persistent lab lifecycle: guests that outlive the Python process.

The elastic E2E suites create guests, use them and destroy them on exit. A lab
does the opposite: ``up`` starts guests and leaves them running, ``down`` stops
them but keeps their disks, and only ``destroy`` (named, explicit) deletes.

Everything it signals or deletes is something it started or created, recorded
in ``state.json`` with the process's kernel start time, and re-checked through
the launcher's ownership test first, so a recycled PID is never signalled.
Taps and the bridge belong to the operator: they are checked, never created.
"""
from __future__ import annotations

import json
import os
import secrets
import shutil
from dataclasses import dataclass
from pathlib import Path
from typing import Callable, Mapping

from tests.e2e.infrastructure.firecracker import BOOT_ARGS, GuestDisks, Launcher, ProcessIdentity, TapInspector
from tests.e2e.infrastructure.workers import WorkerSpec
from tests.e2e.lab.config import ClusterConfig, Guest

STATE_VERSION = 1


@dataclass(frozen=True)
class GuestStatus:
    name: str
    role: str
    address: str
    state: str  # running, stopped, absent (declared, never started) or deferred


class Cluster:
    def __init__(self, config: ClusterConfig, *, artifacts: Mapping[str, str], launcher: Launcher,
                 disks: Callable[[Guest], GuestDisks], network: TapInspector):
        config.validate()
        self.config, self.artifacts = config, dict(artifacts)
        self.launcher, self.disks, self.network = launcher, disks, network

    # -- lifecycle ---------------------------------------------------------------------------------------------

    def up(self, only: list[str] | None = None) -> None:
        """Start every non-deferred guest, or exactly ``only`` (which may name a deferred worker)."""
        names = list(only) if only is not None else [g.name for g in self.config.running()]
        unknown = [n for n in names if n not in {g.name for g in self.config.guests}]
        if unknown:
            raise ValueError(f"unknown guest: {', '.join(unknown)}")
        self.config.directory.mkdir(mode=0o700, parents=True, exist_ok=True)
        state = self._load()
        for name in names:
            guest = self.config.guest(name)
            record = state.get(name)
            if record is None:
                record = self._provision(guest)
            elif not self._owned(record):
                record = self._restart(guest, record)
            state[name] = record
            self._save(state)
            self._write_known_hosts(state)

    def down(self) -> None:
        """Stop the guests this lab started. Disks and identities stay."""
        state = self._load()
        for record in state.values():
            if record["pid"] is not None and self._owned(record):
                self.launcher.stop(ProcessIdentity(record["pid"], record["start_ticks"]), Path(record["config"]))
            record.update(pid=None, start_ticks=None, stage="stopped")
        self._save(state)

    def destroy(self, name: str) -> None:
        """Stop everything and delete the guests' disks. The caller must repeat the lab's own name."""
        if name != self.config.name:
            raise ValueError(f"destroy needs the lab name {self.config.name!r} exactly; nothing was removed")
        guests_dir = self.config.directory / "guests"
        for path in [guests_dir, *(self.config.guest_directory(g.name) for g in self.config.guests)]:
            if path.is_symlink():
                raise RuntimeError(f"{path} is a symlink; refusing to delete through it")
        self.down()
        if guests_dir.exists():
            shutil.rmtree(guests_dir)
        for leftover in ("state.json", "known_hosts"):
            (self.config.directory / leftover).unlink(missing_ok=True)

    def status(self) -> list[GuestStatus]:
        state = self._load()
        result = []
        for guest in self.config.guests:
            record = state.get(guest.name)
            if record is None:
                value = "deferred" if guest.name in self.config.deferred else "absent"
            else:
                value = "running" if self._owned(record) else "stopped"
            result.append(GuestStatus(guest.name, guest.role, guest.address, value))
        return result

    def close(self) -> None:
        """Deliberately does nothing: a lab's guests keep running after this process exits."""

    # -- one guest ---------------------------------------------------------------------------------------------

    def _provision(self, guest: Guest) -> dict:
        directory = self.config.guest_directory(guest.name)
        self.network.verify(guest.tap, self.config.bridge)
        directory.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        try:
            directory.mkdir(mode=0o700)
        except FileExistsError:
            raise RuntimeError(f"guest directory already exists; refusing to adopt {guest.name}") from None
        record = {"name": guest.name, "identity": secrets.token_hex(16), "pid": None, "start_ticks": None,
                  "config": str(directory / "firecracker.json"), "stage": "starting"}
        process = None
        try:
            spec = WorkerSpec(guest.name, guest.address, guest.mac, guest.vcpu, guest.memory_mib)
            self.disks(guest).build(directory, spec, record["identity"])
            self._write_boot_config(guest, directory)
            process = self.launcher.start(Path(self.artifacts["firecracker"]), directory / "firecracker.json",
                                          directory / "console.log")
        except BaseException:
            if process is not None and self.launcher.owns(process, directory / "firecracker.json"):
                self.launcher.stop(process, directory / "firecracker.json")
            shutil.rmtree(directory, ignore_errors=True)
            raise
        record.update(pid=process.pid, start_ticks=process.start_ticks, stage="running")
        return record

    def _restart(self, guest: Guest, record: dict) -> dict:
        directory = self.config.guest_directory(guest.name)
        config = directory / "firecracker.json"
        if not config.is_file() or not (directory / "root.ext4").is_file():
            raise RuntimeError(f"{guest.name} has a record but no disks; destroy the lab and bring it up again")
        self.network.verify(guest.tap, self.config.bridge)
        process = self.launcher.start(Path(self.artifacts["firecracker"]), config, directory / "console.log")
        return {**record, "pid": process.pid, "start_ticks": process.start_ticks, "stage": "running"}

    def _write_boot_config(self, guest: Guest, directory: Path) -> None:
        document = {
            "boot-source": {
                "kernel_image_path": self.artifacts["kernel"],
                "boot_args": f"{BOOT_ARGS} ip={guest.address}:::{self.config.netmask}:{guest.name}:eth0:off"},
            "drives": [
                {"drive_id": "rootfs", "path_on_host": str(directory / "root.ext4"), "is_root_device": True,
                 "is_read_only": False},
                {"drive_id": "observation", "path_on_host": str(directory / "observation.ext4"),
                 "is_root_device": False, "is_read_only": False}],
            "machine-config": {"vcpu_count": guest.vcpu, "mem_size_mib": guest.memory_mib},
            "network-interfaces": [{"iface_id": "eth0", "guest_mac": guest.mac, "host_dev_name": guest.tap}]}
        _write_private(directory / "firecracker.json", document)

    def _owned(self, record: dict) -> bool:
        if record.get("pid") is None:
            return False
        return self.launcher.owns(ProcessIdentity(record["pid"], record["start_ticks"]), Path(record["config"]))

    # -- state -------------------------------------------------------------------------------------------------

    def _load(self) -> dict[str, dict]:
        path = self.config.directory / "state.json"
        if not path.exists():
            return {}
        document = json.loads(path.read_text())
        if document.get("schema_version") != STATE_VERSION or document.get("lab") != self.config.name:
            raise RuntimeError("state.json does not belong to this lab or has an unsupported version")
        return {g["name"]: g for g in document["guests"]}

    def _save(self, state: dict[str, dict]) -> None:
        _write_private(self.config.directory / "state.json", {
            "schema_version": STATE_VERSION, "lab": self.config.name, "guests": list(state.values())})

    def _write_known_hosts(self, state: dict[str, dict]) -> None:
        lines = []
        for name in state:
            guest = self.config.guest(name)
            key = json.loads((self.config.guest_directory(name) / "guest.json").read_text())["ssh_host_public_key"]
            lines.append(f"{guest.address} {key}")
        path = self.config.directory / "known_hosts"
        path.write_text("\n".join(lines) + "\n")
        path.chmod(0o600)


def _write_private(path: Path, value: dict) -> None:
    temporary = path.with_name(path.name + ".tmp")
    with os.fdopen(os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as stream:
        json.dump(value, stream, indent=2)
        stream.flush()
        os.fsync(stream.fileno())
    os.replace(temporary, path)
