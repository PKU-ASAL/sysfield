from pathlib import Path
import pytest
from tests.e2e.infrastructure.firecracker import FirecrackerPlanProvider
from tests.e2e.suites.multihost import require_two_workers
from tests.e2e.infrastructure.workers import WorkerSpec

def test_plan_provider_refuses_runtime_claims(tmp_path: Path):
    provider=FirecrackerPlanProvider({"status":"artifacts_verified","runtime_verified":False})
    spec=WorkerSpec("worker-a","10.20.0.2","02:00:00:00:00:01",2,4096)
    with pytest.raises(RuntimeError,match="not implemented"):
        provider.provision("e2e-worker-000000000001",spec)

def test_multihost_requires_two_workers():
    provider=FirecrackerPlanProvider({"status":"artifacts_verified","runtime_verified":False})
    spec=WorkerSpec("worker-a","10.20.0.2","02:00:00:00:00:01",2,4096)
    with pytest.raises(ValueError,match="exactly two"):
        require_two_workers(provider,"e2e-worker-000000000001",[spec])
