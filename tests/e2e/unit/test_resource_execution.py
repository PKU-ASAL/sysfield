from __future__ import annotations

from types import SimpleNamespace

import pytest

from tests.e2e.harness.stack import Stack
from tests.e2e.support import resource_execution as resource
from tests.e2e.support.resource_execution import assert_same_receipt, journal_sql, validate_run
from tests.e2e.cases.single_host import test_resource_execution as suite


def test_slow_bundle_only_changes_copy_and_contains_bounded_gate(tmp_path):
    source = tmp_path / 'original'
    (source / 'sysbox').mkdir(parents=True)
    original = 'resource "sysbox_node" "web" {}\n'
    (source / 'sysbox' / 'field.sysbox.hcl').write_text(original)
    (source / 'metadata.yaml').write_text('name: example\n')
    resource.make_bundles(source, tmp_path / 'copies')
    assert (source / 'sysbox' / 'field.sysbox.hcl').read_text() == original
    assert (tmp_path / 'copies' / 'fast' / 'sysbox' / 'field.sysbox.hcl').read_text() == original
    slow = (tmp_path / 'copies' / 'slow' / 'sysbox' / 'field.sysbox.hcl').read_text()
    assert 'resource_execution_gate' in slow
    assert resource.STARTED in slow and resource.RELEASE in slow
    assert 'seq 1 180' in slow and 'sleep 1' in slow and 'timeout = 200' in slow


def receipt(**updates):
    value = dict(id='op', operation_key='apply:a:0:1', external_ref='run',
                 topology='cf-owned', generation=0, intent_revision=1,
                 input_digest='digest', apply_deadline='deadline', status='running')
    value.update(updates)
    return value


@pytest.mark.parametrize('field', ['id', 'operation_key', 'external_ref', 'input_digest', 'apply_deadline', 'generation'])
def test_changed_immutable_identity_fails_instead_of_polling(field):
    with pytest.raises(AssertionError, match='identity changed'):
        assert_same_receipt(receipt(), receipt(**{field: 'different'}))


def test_transient_journal_status_does_not_change_receipt_identity():
    assert_same_receipt(receipt(), receipt(status='resupply'))


def test_run_requires_expected_identity_and_explicit_rehydration_flag():
    payload = dict(id='run', topology='cf-owned', operation_key='apply:a:0:1',
                   op='apply', status='running', inputs_required=True)
    validate_run(payload, receipt(), inputs_required=True)
    with pytest.raises(AssertionError):
        validate_run({**payload, 'id': 'replacement-run'}, receipt(), inputs_required=True)
    with pytest.raises(AssertionError):
        validate_run({k: v for k, v in payload.items() if k != 'inputs_required'}, receipt(), inputs_required=True)


def test_poll_does_not_swallow_failures_or_retry_mutations():
    calls = []
    def failed():
        calls.append(True)
        raise AssertionError('run identity changed')
    with pytest.raises(AssertionError, match='identity changed'):
        resource.wait_for('proof', failed, timeout=1, sleep=lambda _: None)
    assert calls == [True]


def test_poll_timeout_uses_injected_clock_without_wall_sleep():
    times = iter([0, 1, 2])
    with pytest.raises(AssertionError, match='proof'):
        resource.wait_for('proof', lambda: None, timeout=1, clock=lambda: next(times), sleep=lambda _: None)


def test_journal_query_is_read_only_and_scoped():
    sql = journal_sql('e2e-owned-123', 'assignment-456')
    assert sql.startswith('SELECT ')
    assert "a.campaign_id='e2e-owned-123'" in sql
    assert "o.assignment_id='assignment-456'" in sql
    assert 'inputs' not in sql and 'encrypted_payload' not in sql
    with pytest.raises(ValueError):
        journal_sql("x'; DELETE FROM assignments; --", 'assignment')


def test_ownership_checks_reject_foreign_services_and_nodes():
    stack = SimpleNamespace(project='sysfield-e2e-0123456789')
    own = {'Config': {'Labels': {'com.docker.compose.project': stack.project,
                                'com.docker.compose.service': 'api'}}}
    resource.require_service_owner(own, stack, 'api')
    with pytest.raises(AssertionError, match='ownership'):
        resource.require_service_owner(own, stack, 'sysbox-api')
    with pytest.raises(AssertionError, match='ownership'):
        resource.require_node_owner({'Config': {'Labels': {'sysbox.topology': 'foreign'}}}, 'cf-owned')


def test_pause_is_always_reversed_after_failed_proof(monkeypatch):
    calls = []
    stack = SimpleNamespace(_compose=lambda *args, **kwargs: calls.append(args))
    monkeypatch.setattr(resource, 'owned_service', lambda *_: 'owned-control-plane')
    with pytest.raises(RuntimeError, match='probe failed'):
        with resource.paused_control_plane(stack):
            raise RuntimeError('probe failed')
    assert calls == [('pause', 'api'), ('unpause', 'api')]


def test_gate_probe_never_executes_in_foreign_resource(monkeypatch):
    provider = SimpleNamespace(get=lambda _: {'resources': [
        {'name': 'web', 'type': 'sysbox_node', 'observation': {'external_id': 'container-id'}}]})
    monkeypatch.setattr(resource, '_inspect', lambda _: {'Config': {'Labels': {'sysbox.topology': 'foreign'}}})
    calls = []
    monkeypatch.setattr(resource, '_docker', lambda *args, **kwargs: calls.append(args))
    with pytest.raises(AssertionError, match='ownership'):
        resource.gate_node(provider, receipt())
    assert calls == []


def test_service_mutation_refuses_non_test_project():
    stack = SimpleNamespace(project='production')
    with pytest.raises(AssertionError, match='isolated'):
        resource.owned_service(stack, 'api')


def test_platform_stops_even_when_diagnostics_fail(monkeypatch, tmp_path):
    calls = []
    def diagnostics():
        raise RuntimeError('diagnostics unavailable')
    stack = SimpleNamespace(reconcile_workers=4,
                            start=lambda: 'endpoints', capture_diagnostics=diagnostics,
                            stop=lambda: calls.append('stop'))
    monkeypatch.setattr(Stack, 'create', lambda _: stack)
    factory = SimpleNamespace(mktemp=lambda _: tmp_path)
    fixture = suite.platform.__wrapped__(factory)
    assert next(fixture) == (stack, 'endpoints')
    with pytest.raises(RuntimeError, match='diagnostics unavailable'):
        next(fixture)
    assert calls == ['stop']
