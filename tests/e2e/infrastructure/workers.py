"""Provider-neutral lifecycle for run-owned E2E worker hosts.

Providers provision, inspect and destroy only resources tagged with the unique
run ID. This module does not mutate the operator host or infer ownership from
names, IPs or Firecracker files.
"""
from __future__ import annotations

from dataclasses import dataclass
from typing import Protocol
import ipaddress
import re


@dataclass(frozen=True)
class WorkerSpec:
    name: str
    endpoint: str
    mac: str
    vcpu: int
    memory_mib: int


@dataclass(frozen=True)
class WorkerState:
    run_id: str
    name: str
    endpoint: str
    identity: str


class WorkerProvider(Protocol):
    def provision(self, run_id: str, spec: WorkerSpec) -> WorkerState: ...
    def inspect(self, expected: WorkerState) -> WorkerState: ...
    def destroy(self, expected: WorkerState) -> None: ...


def validate_specs(specs: list[WorkerSpec]) -> None:
    if not 1 <= len(specs) <= 2:
        raise ValueError("worker cluster supports one or two workers")
    for attr in ("name", "endpoint", "mac"):
        values = [getattr(s, attr) for s in specs]
        if len(set(values)) != len(values):
            raise ValueError(f"worker {attr} values must be unique")
    for spec in specs:
        if not re.fullmatch(r"worker-[a-z0-9-]{1,40}", spec.name):
            raise ValueError("invalid worker name")
        ip = ipaddress.ip_address(spec.endpoint)
        if not ip.is_private or ip.is_unspecified or ip.is_multicast or ip.is_loopback or ip.is_link_local:
            raise ValueError("worker endpoint must be private test address")
        if not re.fullmatch(r"02(:[0-9a-f]{2}){5}", spec.mac):
            raise ValueError("worker MAC must be unique locally-administered unicast")
        if not 1 <= spec.vcpu <= 32 or not 1024 <= spec.memory_mib <= 131072:
            raise ValueError("invalid worker resource limits")


class WorkerCluster:
    def __init__(self, provider: WorkerProvider, run_id: str, specs: list[WorkerSpec]):
        if not re.fullmatch(r"e2e-worker-[a-f0-9]{12}", run_id):
            raise ValueError("invalid worker run ID")
        validate_specs(specs)
        self.provider, self.run_id, self.specs = provider, run_id, tuple(specs)
        self._workers: list[WorkerState] = []

    @property
    def workers(self) -> tuple[WorkerState, ...]:
        return tuple(self._workers)

    def __enter__(self) -> tuple[WorkerState, ...]:
        try:
            for spec in self.specs:
                state = self.provider.provision(self.run_id, spec)
                self._assert_owned(spec, state)
                self._workers.append(state)
            return self.workers
        except BaseException:
            cleanup_errors = self._destroy_owned(False)
            if cleanup_errors:
                raise RuntimeError("worker setup failed and cleanup was incomplete") from cleanup_errors[0]
            raise

    def __exit__(self, exc_type, exc, traceback) -> bool:
        cleanup_errors = self._destroy_owned(exc_type is None)
        if cleanup_errors and exc is not None:
            for error in cleanup_errors:
                exc.add_note(f"worker cleanup: {error}")
        elif cleanup_errors:
            raise RuntimeError(f"worker cleanup incomplete: {cleanup_errors[0]}") from cleanup_errors[0]
        return False

    def _assert_owned(self, spec: WorkerSpec, state: WorkerState) -> None:
        if state.run_id != self.run_id or state.name != spec.name or state.endpoint != spec.endpoint or not state.identity:
            raise RuntimeError("worker provider returned a resource with mismatched ownership")

    def _destroy_owned(self, raise_errors: bool) -> list[Exception]:
        errors = []
        for expected in reversed(self._workers):
            try:
                actual = self.provider.inspect(expected)
                if actual != expected:
                    raise RuntimeError("refusing to delete worker whose ownership changed")
                self.provider.destroy(expected)
            except Exception as err:
                errors.append(err)
        self._workers.clear()
        return errors
