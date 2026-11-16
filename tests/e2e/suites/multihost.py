"""Capability-level multi-worker E2E entry points."""
from __future__ import annotations
from tests.e2e.infrastructure.workers import WorkerCluster, WorkerProvider, WorkerSpec

def require_two_workers(provider: WorkerProvider, run_id: str, specs: list[WorkerSpec]):
    if len(specs) != 2:
        raise ValueError("multi-host E2E requires exactly two worker specifications")
    return WorkerCluster(provider, run_id, specs)
