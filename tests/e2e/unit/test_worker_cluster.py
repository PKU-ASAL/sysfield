from __future__ import annotations

import pytest

from tests.e2e.infrastructure.workers import WorkerCluster, WorkerSpec, WorkerState


class FakeProvider:
    def __init__(self, fail_at: str | None = None):
        self.fail_at = fail_at
        self.started: list[WorkerState] = []
        self.stopped: list[WorkerState] = []

    def provision(self, run_id: str, spec: WorkerSpec) -> WorkerState:
        if spec.name == self.fail_at:
            raise RuntimeError("provision failed")
        state = WorkerState(run_id=run_id, name=spec.name, endpoint=spec.endpoint, identity=f"id:{run_id}:{spec.name}")
        self.started.append(state)
        return state

    def inspect(self, expected: WorkerState) -> WorkerState:
        for state in self.started:
            if state.name == expected.name:
                return state
        return expected

    def destroy(self, expected: WorkerState) -> None:
        self.stopped.append(expected)


def specs():
    return [WorkerSpec("worker-a", "10.20.0.2", "02:00:00:00:00:01", 2, 4096), WorkerSpec("worker-b", "10.20.0.3", "02:00:00:00:00:02", 2, 4096)]


def test_cluster_provisions_unique_workers_and_destroys_in_reverse_order():
    provider = FakeProvider()
    with WorkerCluster(provider, "e2e-worker-000000000123", specs()) as workers:
        assert [w.name for w in workers] == ["worker-a", "worker-b"]
        assert len({w.identity for w in workers}) == 2
    assert [w.name for w in provider.stopped] == ["worker-b", "worker-a"]


def test_partial_provision_failure_rolls_back_only_run_owned_workers():
    provider = FakeProvider(fail_at="worker-b")
    with pytest.raises(RuntimeError, match="provision failed"):
        with WorkerCluster(provider, "e2e-worker-000000000456", specs()):
            pass
    assert [w.name for w in provider.stopped] == ["worker-a"]
    assert all(w.run_id == "e2e-worker-000000000456" for w in provider.stopped)


def test_rejects_duplicate_worker_identity_before_provider_calls():
    provider = FakeProvider()
    invalid = [specs()[0], WorkerSpec("worker-b", "10.20.0.2", "02:00:00:00:00:01", 2, 4096)]
    with pytest.raises(ValueError, match="unique"):
        WorkerCluster(provider, "e2e-worker-000000000789", invalid)
    assert provider.started == []


def test_worker_state_mismatch_blocks_cleanup_of_foreign_resource():
    provider = FakeProvider()
    cluster = WorkerCluster(provider, "e2e-worker-000000000001", specs()[:1])
    cluster.__enter__()
    cluster._workers[0] = WorkerState("other-run", "worker-a", "10.20.0.2", "foreign")
    with pytest.raises(RuntimeError, match="ownership"):
        cluster.__exit__(None, None, None)
    assert provider.stopped == []


def test_provisioned_foreign_resource_is_never_destroyed():
    class ForeignProvider(FakeProvider):
        def provision(self, run_id, spec):
            state = super().provision(run_id, spec)
            return WorkerState("foreign-run", state.name, state.endpoint, state.identity)
    provider = ForeignProvider()
    with pytest.raises(RuntimeError, match="ownership"):
        with WorkerCluster(provider, "e2e-worker-000000000999", specs()[:1]):
            pass
    assert provider.stopped == []


def test_cleanup_error_does_not_mask_test_error():
    class BrokenCleanup(FakeProvider):
        def destroy(self, expected):
            raise RuntimeError("cleanup unavailable")
    provider = BrokenCleanup()
    with pytest.raises(ValueError, match="original failure") as caught:
        with WorkerCluster(provider, "e2e-worker-000000000998", specs()[:1]):
            raise ValueError("original failure")
    assert any("cleanup unavailable" in note for note in getattr(caught.value, "__notes__", []))


def test_public_worker_endpoint_rejected_before_provider_call():
    provider = FakeProvider()
    invalid = [WorkerSpec("worker-a", "8.8.8.8", "02:00:00:00:00:01", 2, 4096)]
    with pytest.raises(ValueError, match="private"):
        WorkerCluster(provider, "e2e-worker-000000000997", invalid)
    assert provider.started == []


def test_failed_cleanup_remains_retryable():
    class RetryProvider(FakeProvider):
        failed = True
        def destroy(self, expected):
            if self.failed:
                raise RuntimeError('temporary cleanup failure')
            super().destroy(expected)
    provider = RetryProvider()
    cluster = WorkerCluster(provider, 'e2e-worker-000000000111', specs()[:1])
    cluster.__enter__()
    with pytest.raises(RuntimeError):
        cluster.__exit__(None, None, None)
    assert len(cluster.workers) == 1
    provider.failed = False
    cluster.__exit__(None, None, None)
    assert cluster.workers == ()


def test_setup_failure_preserved_when_cleanup_also_fails():
    class BrokenProvider(FakeProvider):
        def destroy(self, expected):
            raise RuntimeError('cleanup failed')
    provider = BrokenProvider(fail_at='worker-b')
    cluster = WorkerCluster(provider, 'e2e-worker-000000000112', specs())
    with pytest.raises(RuntimeError, match='provision failed') as caught:
        cluster.__enter__()
    assert caught.value.__notes__
    assert len(cluster.workers) == 1


def test_reentry_rejected_without_creating_more_resources():
    provider = FakeProvider()
    cluster = WorkerCluster(provider, 'e2e-worker-000000000113', specs()[:1])
    cluster.__enter__()
    with pytest.raises(RuntimeError, match='already'):
        cluster.__enter__()
    assert len(provider.started) == 1
    cluster.__exit__(None, None, None)
