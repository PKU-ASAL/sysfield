"""Persistent lab: what the cluster is, and the rules a valid cluster obeys.

A lab is a small, long-lived Firecracker cluster (one control-plane guest, a few
worker guests). Nothing here touches the host: the config is a value that can be
validated and stored. ``cluster.py`` turns it into running guests.
"""
from __future__ import annotations

import ipaddress
import json
import os
import re
from dataclasses import asdict, dataclass, field
from pathlib import Path

SCHEMA_VERSION = 1
NAME = re.compile(r"[a-z][a-z0-9-]{1,30}")
MAC = re.compile(r"02(:[0-9a-f]{2}){5}")
TAP = re.compile(r"[A-Za-z0-9_-]{1,15}")
# The running guests may use at most this share of the memory the host reports free.
MEMORY_SHARE = 0.85


@dataclass(frozen=True)
class Guest:
    name: str
    role: str  # "control" or "worker"
    address: str
    mac: str
    tap: str
    vcpu: int
    memory_mib: int
    root_bytes: int
    observation_bytes: int


@dataclass(frozen=True)
class ClusterConfig:
    name: str
    state_root: str
    bridge: str
    netmask: str
    guests: list[Guest] = field(default_factory=list)
    # Workers declared but not started by ``up``; they join later (a host added mid-run).
    deferred: list[str] = field(default_factory=list)

    @property
    def directory(self) -> Path:
        return Path(self.state_root) / self.name

    def guest_directory(self, name: str) -> Path:
        return self.directory / "guests" / name

    def guest(self, name: str) -> Guest:
        for guest in self.guests:
            if guest.name == name:
                return guest
        raise KeyError(name)

    def running(self) -> list[Guest]:
        return [g for g in self.guests if g.name not in self.deferred]

    def total_memory_mib(self, *, running_only: bool = False) -> int:
        return sum(g.memory_mib for g in (self.running() if running_only else self.guests))

    def validate(self, host_free_mib: int | None = None) -> None:
        if not NAME.fullmatch(self.name):
            raise ValueError("invalid lab name")
        if not TAP.fullmatch(self.bridge):
            raise ValueError("invalid bridge name")
        controls = [g for g in self.guests if g.role == "control"]
        if len(controls) != 1 or any(g.role not in ("control", "worker") for g in self.guests):
            raise ValueError("a lab needs exactly one control guest and otherwise only workers")
        try:
            network = ipaddress.ip_network(f"{self.guests[0].address}/{self.netmask}", strict=False)
        except (IndexError, ValueError):
            raise ValueError("invalid bridge network") from None
        for guest in self.guests:
            self._validate_guest(guest, network)
        for attr in ("name", "address", "mac", "tap"):
            values = [getattr(g, attr) for g in self.guests]
            if len(set(values)) != len(values):
                raise ValueError(f"guest {attr} values must be unique")
        workers = {g.name for g in self.guests if g.role == "worker"}
        if not set(self.deferred) <= workers or len(set(self.deferred)) != len(self.deferred):
            raise ValueError("deferred guests must be declared workers")
        if not workers - set(self.deferred):
            raise ValueError("deferred guests must leave at least one worker running")
        if host_free_mib is not None and self.total_memory_mib(running_only=True) > host_free_mib * MEMORY_SHARE:
            raise ValueError(f"memory: the running guests need {self.total_memory_mib(running_only=True)} MiB, "
                             f"more than {int(MEMORY_SHARE * 100)}% of the {host_free_mib} MiB the host has free")

    def _validate_guest(self, guest: Guest, network) -> None:
        if not NAME.fullmatch(guest.name):
            raise ValueError(f"invalid guest name {guest.name!r}")
        try:
            address = ipaddress.ip_address(guest.address)
        except ValueError:
            raise ValueError(f"invalid address for {guest.name}") from None
        if not address.is_private or address.is_loopback or address.is_link_local or address.is_multicast:
            raise ValueError(f"{guest.name} must use a private address")
        if address not in network:
            raise ValueError(f"{guest.name} is outside the bridge network {network}")
        if not MAC.fullmatch(guest.mac):
            raise ValueError(f"{guest.name} needs a locally administered unicast MAC")
        if not TAP.fullmatch(guest.tap):
            raise ValueError(f"invalid tap name for {guest.name}")
        if not 1 <= guest.vcpu <= 32 or not 1024 <= guest.memory_mib <= 131072 or guest.root_bytes <= 0 \
                or guest.observation_bytes <= 0:
            raise ValueError(f"invalid resource limits for {guest.name}")

    def save(self, path: Path) -> None:
        path = Path(path)
        temporary = path.with_name(path.name + ".tmp")
        document = {"schema_version": SCHEMA_VERSION, **asdict(self)}
        with os.fdopen(os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as stream:
            json.dump(document, stream, indent=2)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)

    @classmethod
    def load(cls, path: Path) -> "ClusterConfig":
        document = json.loads(Path(path).read_text())
        if document.get("schema_version") != SCHEMA_VERSION:
            raise ValueError(f"unsupported lab schema version {document.get('schema_version')!r}")
        return cls(name=document["name"], state_root=document["state_root"], bridge=document["bridge"],
                   netmask=document["netmask"], guests=[Guest(**g) for g in document["guests"]],
                   deferred=list(document["deferred"]))
