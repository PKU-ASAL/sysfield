"""Shared prequeue filter helper."""
from __future__ import annotations

from tests.e2e.harness.observability import docker, service_id


def gate_metrics(stack):
    consumer = service_id(stack, "observation-consumer")
    raw = docker("exec", consumer, "wget", "-qO-", "http://tetragon:2113/metrics").stdout
    selected = {}
    for line in raw.splitlines():
        parts = line.split()
        if len(parts) == 2 and parts[0].startswith("sysfield_observation_prequeue_"):
            selected[parts[0]] = float(parts[1])
    return selected
