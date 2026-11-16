"""Trusting remote worker hosts in the Sysbox API configuration.

Each worker host signs its receipts with its own key, and the API only loads
the keys its configuration names at startup. These tests run the same POSIX
step as deployment: declaring a worker, importing its public key and updating
an already published API configuration without touching keys or identities.
"""
from __future__ import annotations

import hashlib
import json
import os
import sys
from pathlib import Path

import pytest

from test_sysbox_setup_recovery import AGENT_ID, enroll, instance, invoke_log, prepare, sysbox_setup

KEY_A = bytes(range(32))
KEY_B = bytes(range(32, 64))


def trust(case, worker: str, key: bytes, **kwargs):
    result = case['run']('trust-worker', stdin=key, payload_kind='worker_key', worker_key_id=worker, **kwargs)
    return result, sysbox_setup.parse_report(result.stdout.decode())


def api_config(case) -> dict:
    return json.loads((case['dirs']['setup'] / 'api/sysbox.yaml').read_text())


def host_keys(case) -> dict:
    return api_config(case)['api']['execution_grant']['host_public_key_files']


def digest_of(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def snapshot(case) -> dict[str, str]:
    """Private material that adding a worker must never change."""
    setup = case['dirs']['setup']
    paths = [setup / 'authority' / name for name in ('issuer.key', 'host.key', 'issuer.pub', 'host.pub')]
    paths += [setup / 'host/identity.json', case['dirs']['agent'] / 'identity.json', setup / 'host/sysbox.yaml']
    return {str(path): digest_of(path) for path in paths if path.exists()}


def enrolled_without_workers(tmp_path):
    case = instance(tmp_path)
    prepare(case)
    result, report = enroll(case, allow_register=True)
    assert result.returncode == 0 and report['stage'] == 'enrolled'
    return case


# ── derived configuration ────────────────────────────────────────────────────

def test_configuration_without_workers_is_unchanged():
    config = json.loads(sysbox_setup.configurations({'host_backend': 'x'}, AGENT_ID)['api/sysbox.yaml'])
    assert config['api']['execution_grant']['host_public_key_files'] == {AGENT_ID: '/etc/sysbox-api/host.pub'}
    assert sysbox_setup.configurations({'host_backend': 'x'}, AGENT_ID) == \
        sysbox_setup.configurations({'host_backend': 'x'}, AGENT_ID, ())


def test_each_declared_worker_gets_its_own_key_binding():
    configs = sysbox_setup.configurations({'host_backend': 'x'}, AGENT_ID, ('worker-a', 'worker-b'))
    assert json.loads(configs['api/sysbox.yaml'])['api']['execution_grant']['host_public_key_files'] == {
        AGENT_ID: '/etc/sysbox-api/host.pub',
        'worker-a': '/etc/sysbox-api/hosts/worker-a.pub',
        'worker-b': '/etc/sysbox-api/hosts/worker-b.pub'}
    # Only the API learns about workers; the local host and agent are unaffected.
    base = sysbox_setup.configurations({'host_backend': 'x'}, AGENT_ID)
    assert configs['host/sysbox.yaml'] == base['host/sysbox.yaml']
    assert configs['worker/agent.yaml'] == base['worker/agent.yaml']


def test_worker_list_is_order_independent():
    assert sysbox_setup.worker_agent_ids('worker-b, worker-a', AGENT_ID) == ('worker-a', 'worker-b')
    assert sysbox_setup.worker_agent_ids('worker-a worker-b', AGENT_ID) == ('worker-a', 'worker-b')
    assert sysbox_setup.worker_agent_ids('', AGENT_ID) == ()


@pytest.mark.parametrize('value', ['worker-a,worker-a', AGENT_ID, 'worker-a,x/../y', '../escape', 'a;rm', '.hidden'])
def test_ambiguous_or_unsafe_worker_ids_are_rejected(value):
    with pytest.raises(ValueError):
        sysbox_setup.worker_agent_ids(value, AGENT_ID)


# ── importing a worker's public key ──────────────────────────────────────────

def test_trusting_a_worker_publishes_its_public_key_read_only(tmp_path):
    case = instance(tmp_path, workers=('worker-a',))
    result, report = trust(case, 'worker-a', KEY_A)
    target = case['dirs']['setup'] / 'api/hosts/worker-a.pub'
    assert result.returncode == 0, report
    assert target.read_bytes() == KEY_A and target.stat().st_mode & 0o777 == 0o444
    assert (case['dirs']['setup'] / 'api/hosts').stat().st_mode & 0o777 == 0o700


def test_trusting_the_same_key_again_changes_nothing(tmp_path):
    case = instance(tmp_path, workers=('worker-a',))
    trust(case, 'worker-a', KEY_A)
    target = case['dirs']['setup'] / 'api/hosts/worker-a.pub'
    before = target.stat().st_mtime_ns
    result, _ = trust(case, 'worker-a', KEY_A)
    assert result.returncode == 0 and target.stat().st_mtime_ns == before


def test_a_trusted_key_is_never_replaced_by_another(tmp_path):
    case = instance(tmp_path, workers=('worker-a',))
    trust(case, 'worker-a', KEY_A)
    result, report = trust(case, 'worker-a', KEY_B)
    assert result.returncode == 1 and report['blocked']
    assert 'worker_key_conflict' in report['conflicts']
    assert (case['dirs']['setup'] / 'api/hosts/worker-a.pub').read_bytes() == KEY_A


@pytest.mark.parametrize('key', [b'', KEY_A[:31], KEY_A + b'x'])
def test_a_key_of_the_wrong_size_is_not_stored(tmp_path, key):
    case = instance(tmp_path, workers=('worker-a',))
    result, report = trust(case, 'worker-a', key)
    assert result.returncode == 1 and 'worker_key_invalid' in report['conflicts']
    hosts = case['dirs']['setup'] / 'api/hosts'
    assert not hosts.exists() or list(hosts.iterdir()) == []


def test_an_undeclared_worker_cannot_be_trusted(tmp_path):
    case = instance(tmp_path, workers=('worker-a',))
    result, report = trust(case, 'worker-b', KEY_B)
    assert result.returncode == 1 and 'worker_not_declared' in report['conflicts']
    assert not (case['dirs']['setup'] / 'api/hosts/worker-b.pub').exists()


def test_a_symlinked_key_directory_is_refused(tmp_path):
    case = instance(tmp_path, workers=('worker-a',))
    api = case['dirs']['setup'] / 'api'
    api.mkdir(mode=0o700)
    elsewhere = tmp_path / 'elsewhere'
    elsewhere.mkdir()
    (api / 'hosts').symlink_to(elsewhere)
    result, report = trust(case, 'worker-a', KEY_A)
    assert result.returncode == 1 and report['blocked']
    assert list(elsewhere.iterdir()) == []


# ── a new instance that starts with workers ──────────────────────────────────

def test_prepare_withholds_the_api_configuration_until_every_worker_key_is_trusted(tmp_path):
    case = instance(tmp_path, workers=('worker-a', 'worker-b'))
    trust(case, 'worker-a', KEY_A)
    result = case['run']('prepare')
    report = sysbox_setup.parse_report(result.stdout.decode())
    assert result.returncode == 1 and report['stage'] == 'prepare_incomplete'
    assert 'worker_key_worker-b' in report['missing'] and 'trust_worker' in report['actions']
    # The API would refuse to start on a configuration naming an absent key.
    assert not (case['dirs']['setup'] / 'api/sysbox.yaml').exists()
    assert not (case['dirs']['setup'] / 'prepared').exists()


def test_issuer_public_key_exists_before_any_worker_key_is_trusted(tmp_path):
    # A worker needs the issuer public key to generate the host key it hands
    # back; waiting for that key first would deadlock a new deployment.
    case = instance(tmp_path, workers=('worker-a',))
    assert case['run']('prepare').returncode == 1
    setup = case['dirs']['setup']
    assert (setup / 'worker/issuer.pub').read_bytes() == (setup / 'authority/issuer.pub').read_bytes()
    trust(case, 'worker-a', KEY_A)
    report = prepare(case)
    assert report['stage'] == 'prepared' and sorted(host_keys(case)) == [AGENT_ID, 'worker-a']
    assert sum(line.startswith('init ') for line in invoke_log(case['log'])) == 1


def test_prepare_publishes_a_configuration_naming_every_trusted_worker(tmp_path):
    case = instance(tmp_path, workers=('worker-a', 'worker-b'))
    trust(case, 'worker-a', KEY_A)
    trust(case, 'worker-b', KEY_B)
    report = prepare(case)
    assert report['stage'] == 'prepared' and report['idempotent']
    assert sorted(host_keys(case)) == [AGENT_ID, 'worker-a', 'worker-b']
    assert case['check']()['api_workers'] == ['worker-a', 'worker-b']


# ── adding a worker to an instance that is already running ───────────────────

def test_declaring_a_worker_is_reported_as_a_pending_update_not_a_conflict(tmp_path):
    enrolled_without_workers(tmp_path)
    later = instance(tmp_path, workers=('worker-a',))
    report = later['check'](prior_api_config=instance(tmp_path)['expected']['api/sysbox.yaml'])
    assert not report['blocked'] and report['conflicts'] == []
    assert {'config_api_workers', 'worker_key_worker-a'} <= set(report['missing'])
    assert {'trust_worker', 'prepare'} <= set(report['actions'])
    assert not report['idempotent'] and report['api_workers'] == []


def test_update_is_applied_only_after_the_key_is_trusted(tmp_path):
    before = enrolled_without_workers(tmp_path)
    prior = before['expected']['api/sysbox.yaml']
    later = instance(tmp_path, workers=('worker-a',))
    result = later['run']('prepare', prior_api_config=prior)
    assert result.returncode == 1
    assert digest_of(later['dirs']['setup'] / 'api/sysbox.yaml') == prior

    trust(later, 'worker-a', KEY_A, prior_api_config=prior)
    report = prepare(later, prior_api_config=prior)
    assert report['stage'] == 'enrolled' and report['idempotent'] and report['missing'] == []
    assert sorted(host_keys(later)) == [AGENT_ID, 'worker-a']
    assert digest_of(later['dirs']['setup'] / 'api/sysbox.yaml') == later['expected']['api/sysbox.yaml']
    assert (later['dirs']['setup'] / 'api/sysbox.yaml').stat().st_mode & 0o777 == 0o600


def test_adding_a_worker_keeps_keys_identities_and_registration(tmp_path):
    before = enrolled_without_workers(tmp_path)
    private = snapshot(before)
    registrations = sum('agent register' in line for line in invoke_log(before['log']))
    later = instance(tmp_path, workers=('worker-a',))
    prior = before['expected']['api/sysbox.yaml']
    trust(later, 'worker-a', KEY_A, prior_api_config=prior)
    prepare(later, prior_api_config=prior)
    assert snapshot(later) == private
    log = invoke_log(later['log'])
    assert sum('agent register' in line for line in log) == registrations
    assert sum(line.startswith('init ') for line in log) == 1
    # Once applied, no prior hash is needed and nothing is pending.
    assert later['check']()['stage'] == 'enrolled' and prepare(later)['idempotent']


def test_a_second_worker_can_be_added_later(tmp_path):
    enrolled_without_workers(tmp_path)
    one = instance(tmp_path, workers=('worker-a',))
    trust(one, 'worker-a', KEY_A, prior_api_config=instance(tmp_path)['expected']['api/sysbox.yaml'])
    prepare(one, prior_api_config=instance(tmp_path)['expected']['api/sysbox.yaml'])
    two = instance(tmp_path, workers=('worker-a', 'worker-b'))
    prior = one['expected']['api/sysbox.yaml']
    assert two['check'](prior_api_config=prior)['api_workers'] == ['worker-a']
    trust(two, 'worker-b', KEY_B, prior_api_config=prior)
    prepare(two, prior_api_config=prior)
    assert sorted(host_keys(two)) == [AGENT_ID, 'worker-a', 'worker-b']
    assert (two['dirs']['setup'] / 'api/hosts/worker-a.pub').read_bytes() == KEY_A


def test_configuration_changed_by_other_means_stays_a_conflict(tmp_path):
    before = enrolled_without_workers(tmp_path)
    config = before['dirs']['setup'] / 'api/sysbox.yaml'
    config.chmod(0o600)
    config.write_bytes(config.read_bytes().replace(b'observe_only', b'enforce'))
    tampered = digest_of(config)
    later = instance(tmp_path, workers=('worker-a',))
    trust(later, 'worker-a', KEY_A)
    result = later['run']('prepare', prior_api_config=before['expected']['api/sysbox.yaml'])
    report = sysbox_setup.parse_report(result.stdout.decode())
    assert result.returncode == 1 and 'configuration_drift_api' in report['conflicts']
    assert digest_of(config) == tampered


def test_a_trusted_worker_cannot_be_dropped_by_editing_the_list(tmp_path):
    case = instance(tmp_path, workers=('worker-a',))
    trust(case, 'worker-a', KEY_A)
    prepare(case)
    applied = digest_of(case['dirs']['setup'] / 'api/sysbox.yaml')
    without = instance(tmp_path)
    report = without['check'](prior_api_config=applied)
    assert report['blocked'] and 'trusted_worker_undeclared_worker-a' in report['conflicts']
    result = without['run']('prepare', prior_api_config=applied)
    assert result.returncode == 1
    assert digest_of(case['dirs']['setup'] / 'api/sysbox.yaml') == applied
    assert (case['dirs']['setup'] / 'api/hosts/worker-a.pub').read_bytes() == KEY_A


def test_a_missing_key_for_an_already_trusted_worker_blocks(tmp_path):
    case = instance(tmp_path, workers=('worker-a',))
    trust(case, 'worker-a', KEY_A)
    prepare(case)
    key = case['dirs']['setup'] / 'api/hosts/worker-a.pub'
    key.unlink()
    report = case['check']()
    # The API refuses to start when a configured key is absent.
    assert report['blocked'] and 'worker_key_missing_worker-a' in report['conflicts']
    assert 'trust_worker' in report['actions']


def test_interrupted_update_converges_without_a_mixed_configuration(tmp_path):
    before = enrolled_without_workers(tmp_path)
    prior = before['expected']['api/sysbox.yaml']
    private = snapshot(before)
    later = instance(tmp_path, workers=('worker-a',))
    trust(later, 'worker-a', KEY_A, prior_api_config=prior)
    config = later['dirs']['setup'] / 'api/sysbox.yaml'
    interrupted = later['run']('prepare', prior_api_config=prior, fault=1)
    assert interrupted.returncode == 75
    assert digest_of(config) in (prior, later['expected']['api/sysbox.yaml'])
    report = prepare(later, prior_api_config=prior)
    assert report['idempotent'] and digest_of(config) == later['expected']['api/sysbox.yaml']
    assert snapshot(later) == private
    assert not [p for p in (later['dirs']['setup'] / 'api').iterdir() if p.name.startswith('.setup-tmp')]


# ── choosing the prior configuration from a read-only report ─────────────────

def settings(workers=()):
    return {'agent_id': AGENT_ID, 'backend': 'x', 'workers': tuple(workers)}


def drift_report(api_workers):
    return {'conflicts': ['configuration_drift_api'], 'api_workers': list(api_workers)}


def test_prior_configuration_is_derived_from_the_workers_already_applied():
    expected = hashlib.sha256(
        sysbox_setup.configurations({'host_backend': 'x'}, AGENT_ID, ('worker-a',))['api/sysbox.yaml']).hexdigest()
    assert sysbox_setup.prior_api_config(drift_report(['worker-a']), settings(['worker-a', 'worker-b'])) == expected


@pytest.mark.parametrize('report,workers', [
    ({'conflicts': [], 'api_workers': []}, ['worker-a']),              # nothing to update
    (drift_report(['worker-a']), ['worker-a']),                        # same set: real drift
    (drift_report(['worker-a', 'worker-z']), ['worker-a', 'worker-b']),  # would drop worker-z
])
def test_no_prior_configuration_is_offered_unless_workers_were_only_added(report, workers):
    assert sysbox_setup.prior_api_config(report, settings(workers)) is None


def test_reports_never_contain_the_imported_key(tmp_path):
    case = instance(tmp_path, workers=('worker-a',))
    key = b'K' * 32
    result, _ = trust(case, 'worker-a', key)
    assert key not in result.stdout and key not in result.stderr


# ── the runner around the step ───────────────────────────────────────────────

def full_settings(workers=()):
    return settings(workers) | {'api_url': 'http://127.0.0.1:39876', 'substrates': 'docker', 'token': ''}


def test_step_receives_the_declared_workers_and_the_key_being_imported():
    env = sysbox_setup.step_environment('trust-worker', full_settings(['worker-a', 'worker-b']), {
        name: b'' for name in ('api/sysbox.yaml', 'host/sysbox.yaml', 'worker/agent.yaml')},
        allow_register=False, payload='worker_key', worker_key_id='worker-b', prior_api_config='abc')
    assert env['WORKER_IDS'] == 'worker-a worker-b'
    assert env['WORKER_KEY_ID'] == 'worker-b' and env['PRIOR_API_CONFIG_SHA256'] == 'abc'


def scripted(monkeypatch, reports):
    calls = []

    def execute(ctx, image, action, settings, **kwargs):
        calls.append(kwargs.get('prior_api_config', ''))
        return dict(reports[len(calls) - 1])
    monkeypatch.setattr(sysbox_setup, 'execute_step', execute)
    return calls


def test_a_pending_worker_update_is_retried_with_the_prior_configuration(monkeypatch):
    pending = {'stage': 'conflict', 'conflicts': ['configuration_drift_api'], 'api_workers': [], 'blocked': True}
    done = {'stage': 'enrolled', 'conflicts': [], 'api_workers': ['worker-a'], 'blocked': False}
    calls = scripted(monkeypatch, [pending, done])
    report = sysbox_setup.run_step(None, 'image', 'prepare', full_settings(['worker-a']))
    assert report == done
    assert calls == ['', sysbox_setup.prior_api_config(pending, full_settings(['worker-a']))]


def test_real_drift_is_reported_once_and_not_retried(monkeypatch):
    drift = {'stage': 'conflict', 'conflicts': ['configuration_drift_api'], 'api_workers': [], 'blocked': True}
    calls = scripted(monkeypatch, [drift])
    assert sysbox_setup.run_step(None, 'image', 'check', full_settings()) == drift
    assert calls == ['']


def test_worker_key_file_must_be_a_plain_32_byte_file(tmp_path):
    good = tmp_path / 'host.pub'
    good.write_bytes(KEY_A)
    assert sysbox_setup.read_worker_key(good) == KEY_A
    short = tmp_path / 'short.pub'
    short.write_bytes(KEY_A[:16])
    link = tmp_path / 'link.pub'
    link.symlink_to(good)
    for bad in (short, link, tmp_path / 'absent.pub', tmp_path):
        with pytest.raises(ValueError):
            sysbox_setup.read_worker_key(bad)


def test_cli_forwards_the_worker_and_its_key_to_the_setup_step(monkeypatch, tmp_path):
    import sysfield
    key = tmp_path / 'host.pub'
    key.write_bytes(KEY_A)
    commands = []
    monkeypatch.setattr(sysfield, '_run', commands.append)
    monkeypatch.setattr(sys, 'argv', ['sysfield', 'sysbox', 'trust-worker', '--agent-id', 'worker-a',
                                      '--host-public-key', str(key), '--env-file', str(tmp_path / 'instance.env')])
    sysfield.main()
    (command,) = commands
    assert command[2:] == ['trust-worker', '--env-file', str(tmp_path / 'instance.env'),
                           '--agent-id', 'worker-a', '--host-public-key', str(key)]
