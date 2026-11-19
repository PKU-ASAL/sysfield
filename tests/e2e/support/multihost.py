"""Shared multi-host lab fixture and constants."""
from __future__ import annotations

import os
from pathlib import Path

import pytest

from tests.e2e.harness.evidence import Evidence
from tests.e2e.harness.multihost import MultiHostStack
from tests.e2e.infrastructure.lab import LabConfig, WorkerLab

ROOT = Path(__file__).resolve().parents[3]
SCENARIO = "test-L1-struts2-rce"  # one Docker node, one vCPU, HTTP on 8080


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    lab_file = os.environ.get("E2E_WORKER_LAB")
    if not lab_file:
        raise RuntimeError("multi-host E2E requires E2E_WORKER_LAB; see tests/e2e/env/worker-lab.example.json")
    config = LabConfig.load(Path(lab_file))
    with WorkerLab(config) as lab:
        stack = MultiHostStack(lab, tmp_path_factory.mktemp("e2e-multihost"))
        evidence = Evidence(lab.run_id)
        try:
            endpoints = stack.start()
            yield stack, endpoints, evidence
        finally:
            evidence.write(lab.run_dir / "evidence.json")
            stack.capture_diagnostics()
            stack.stop()
