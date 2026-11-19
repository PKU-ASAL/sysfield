import pytest
from tests.e2e.support.capacity import collect_ready, sample_summary


def test_ready_samples_are_recorded_once_and_failed_assignments_fail():
    samples = {}
    assert not collect_ready([{'assignment_id': 'a', 'active': True, 'outcome': 'pending'}], samples, 1, 1)
    assert collect_ready([{'assignment_id': 'a', 'active': True, 'outcome': 'ready'}], samples, 2, 1)
    collect_ready([{'assignment_id': 'a', 'active': True, 'outcome': 'ready'}], samples, 3, 1)
    assert samples == {'a': 2}
    with pytest.raises(AssertionError, match='failed'):
        collect_ready([{'assignment_id': 'a', 'active': True, 'outcome': 'failed'}], {}, 1, 1)


def test_summary_requires_full_cohort_and_contains_no_identities():
    with pytest.raises(AssertionError):
        sample_summary({'private-id': 3}, teams=2, workers=1, cleanup_seconds=1)
    summary = sample_summary({'private-a': 3, 'private-b': 7}, teams=2, workers=4, cleanup_seconds=2)
    assert summary['ready_seconds'] == [3, 7]
    assert summary['max_ready_seconds'] == 7
    assert summary['teams'] == 2 and summary['workers'] == 4
    assert 'private' not in str(summary)


def test_missing_or_extra_cohort_is_rejected():
    assert not collect_ready([], {}, 1, 2)
    with pytest.raises(AssertionError, match='cohort'):
        collect_ready([{'assignment_id': str(i), 'active': True, 'outcome': 'ready'} for i in range(3)], {}, 1, 2)


def test_unconfirmed_cleanup_keeps_ledger_and_stops_sampling(monkeypatch):
    from types import SimpleNamespace
    from tests.e2e.cases.private import test_capacity as capacity
    calls = []
    stack = SimpleNamespace(project='sysfield-e2e-owned', capture_diagnostics=lambda: calls.append('diagnostics'),
                            stop=lambda: calls.append('down'))
    flow = SimpleNamespace(campaign_id='campaign', best_effort_cleanup=lambda: calls.append('cleanup'))
    monkeypatch.setattr(capacity.CleanupAssertions, 'for_stack', lambda _: SimpleNamespace(verify=lambda _: SimpleNamespace(clean=False)))
    with pytest.raises(pytest.exit.Exception, match='retained'):
        capacity.finish_sample(stack, flow)
    assert calls == ['cleanup', 'diagnostics']


def test_clean_sample_stops_even_when_diagnostics_fail(monkeypatch):
    from types import SimpleNamespace
    from tests.e2e.cases.private import test_capacity as capacity
    calls = []
    def diagnostics():
        raise RuntimeError('diagnostics failed')
    stack = SimpleNamespace(project='owned', capture_diagnostics=diagnostics, stop=lambda: calls.append('down'))
    flow = SimpleNamespace(campaign_id='campaign', best_effort_cleanup=lambda: None)
    monkeypatch.setattr(capacity.CleanupAssertions, 'for_stack', lambda _: SimpleNamespace(verify=lambda _: SimpleNamespace(clean=True)))
    with pytest.raises(RuntimeError, match='diagnostics failed'):
        capacity.finish_sample(stack, flow)
    assert calls == ['down']
