"""Firecracker provider adapter boundary for worker E2E.

The provider is deliberately plan-only until a worker template containing
Docker/Sysbox/WireGuard/Tetragon is approved. It consumes the same immutable
artifact inventory as the preflight tool and never copies registered identities.
"""
from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
import json

from tests.e2e.infrastructure.workers import WorkerProvider, WorkerSpec, WorkerState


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
