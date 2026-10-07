from __future__ import annotations

from tests.e2e.harness.cleanup import CleanupAssertions, CleanupResult


def test_cleanup_detects_residual_resources() -> None:
    assertions = CleanupAssertions(
        list_topologies=lambda cid: ["cf-e2e-team-a-abcdefgh-g0"],
        list_containers=lambda cid: ["web"],
        count=lambda kind, cid: {"leases": 1, "packages": 2, "subnets": 3}[kind],
    )
    result = assertions.verify("e2e")
    assert result.topologies == ["cf-e2e-team-a-abcdefgh-g0"]
    assert result.containers == ["web"]
    assert result.active_leases == 1
    assert result.packages == 2
    assert result.active_subnets == 3
    assert not result.clean
    assert result.residual()


def test_cleanup_reports_clean_when_nothing_residual() -> None:
    assertions = CleanupAssertions(
        list_topologies=lambda cid: [],
        list_containers=lambda cid: [],
        count=lambda kind, cid: 0,
    )
    result = assertions.verify("e2e")
    assert result.clean
    assert not result.residual()


def test_cleanup_queries_each_kind_for_the_campaign() -> None:
    kinds: list[str] = []

    def count(kind: str, cid: str) -> int:
        kinds.append(kind)
        return 0

    CleanupAssertions(list_topologies=lambda c: [], list_containers=lambda c: [], count=count).verify("e2e")
    assert kinds == ["leases", "packages", "subnets"]


def test_cleanup_result_is_a_dataclass_with_expected_fields() -> None:
    result = CleanupResult("e2e", [], [], 0, 0, 0)
    assert result.campaign_id == "e2e"
    assert result.clean


def test_failed_container_inventory_never_means_clean(monkeypatch):
    import subprocess
    import pytest
    from tests.e2e.harness import cleanup
    monkeypatch.setattr(cleanup.subprocess, 'run', lambda *args, **kwargs: subprocess.CompletedProcess(args, 1, '', 'daemon unavailable'))
    with pytest.raises(RuntimeError, match='container inventory'):
        cleanup._list_containers('test-campaign')
