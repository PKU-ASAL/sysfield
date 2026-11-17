"""Preparing a remote worker host.

A worker generates its own host key, imports the control plane's issuer public
key and registers its own agent identity. It never holds the issuer private key
or an API configuration. The same POSIX step as the control plane runs here.
"""
from __future__ import annotations

import hashlib
import json
from pathlib import Path

import pytest
import yaml

from test_sysbox_setup_recovery import AGENT_ID, ROOT, enroll, instance, invoke_log, prepare, sysbox_setup

import compose
from instance import resolve_instance

ISSUER = bytes(range(100, 132))
OTHER_ISSUER = bytes(range(132, 164))


def worker(tmp_path, issuer=ISSUER):
    return instance(tmp_path, role='worker', issuer_public_key=issuer)


def tree(root: Path) -> dict[str, str]:
    return {str(path.relative_to(root)): hashlib.sha256(path.read_bytes()).hexdigest()
            for path in sorted(root.rglob('*')) if path.is_file() and path.name != '.bootstrap.lock'}


# ── derived configuration ────────────────────────────────────────────────────

def test_a_worker_derives_no_api_configuration():
    standalone = sysbox_setup.configurations({'host_backend': 'x'}, AGENT_ID)
    derived = sysbox_setup.configurations({'host_backend': 'x'}, AGENT_ID, (), 'worker')
    assert sorted(derived) == ['host/sysbox.yaml', 'worker/agent.yaml']
    assert derived['host/sysbox.yaml'] == standalone['host/sysbox.yaml']
    assert derived['worker/agent.yaml'] == standalone['worker/agent.yaml']


# ── prepare ──────────────────────────────────────────────────────────────────

def test_worker_generates_its_host_key_and_imports_the_issuer_public_key(tmp_path):
    case = worker(tmp_path)
    report = prepare(case)
    setup = case['dirs']['setup']
    assert report['stage'] == 'prepared' and report['idempotent']
    assert (setup / 'authority/issuer.pub').read_bytes() == ISSUER
    assert (setup / 'worker/issuer.pub').read_bytes() == ISSUER
    assert (setup / 'worker/host.pub').read_bytes() == (setup / 'authority/host.pub').read_bytes()
    assert (setup / 'host/host.key').read_bytes() == (setup / 'authority/host.key').read_bytes()
    assert (setup / 'host/host.key').stat().st_mode & 0o777 == 0o600
    assert (setup / 'host/sysbox.yaml').exists() and (setup / 'worker/agent.yaml').exists()


def test_worker_never_holds_an_issuer_private_key_or_api_configuration(tmp_path):
    case = worker(tmp_path)
    prepare(case)
    setup = case['dirs']['setup']
    names = [str(path.relative_to(setup)) for path in setup.rglob('*')]
    assert not [name for name in names if 'issuer.key' in name]
    assert not (setup / 'api').exists()
    # The key pair generated alongside the host key is discarded, not left behind.
    assert not [name for name in names if name.startswith('.authority')]
    for path in setup.rglob('*'):
        if path.is_file():
            assert b'issuer-private-fixture' not in path.read_bytes()


def test_worker_prepare_is_idempotent_and_keeps_its_host_key(tmp_path):
    case = worker(tmp_path)
    prepare(case)
    before = tree(case['dirs']['setup'])
    again = prepare(case)
    assert again['stage'] == 'prepared' and again['idempotent']
    assert tree(case['dirs']['setup']) == before
    assert sum(line.startswith('init ') for line in invoke_log(case['log'])) == 1


@pytest.mark.parametrize('issuer', [None, b'', ISSUER[:31], ISSUER + b'x'])
def test_worker_prepare_needs_a_well_formed_issuer_public_key(tmp_path, issuer):
    case = worker(tmp_path, issuer)
    result = case['run']('prepare')
    report = sysbox_setup.parse_report(result.stdout.decode())
    assert result.returncode == 1 and report['blocked']
    assert 'issuer_public_key_missing' in report['conflicts']
    assert not (case['dirs']['setup'] / 'authority').exists()
    assert invoke_log(case['log']) == []


def test_a_different_issuer_is_never_adopted(tmp_path):
    prepare(worker(tmp_path))
    before = tree(tmp_path / 'security')
    later = worker(tmp_path, OTHER_ISSUER)
    result = later['run']('prepare')
    report = sysbox_setup.parse_report(result.stdout.decode())
    assert result.returncode == 1 and 'issuer_public_key_conflict' in report['conflicts']
    assert tree(tmp_path / 'security') == before


def test_prepared_worker_does_not_need_the_issuer_key_again(tmp_path):
    prepare(worker(tmp_path))
    assert prepare(worker(tmp_path, None))['idempotent']


def test_interrupted_worker_prepare_converges_with_one_host_key(tmp_path):
    fault = 1
    while True:
        root = tmp_path / f'fault-{fault}'
        root.mkdir()
        case = worker(root)
        result = case['run']('prepare', fault=fault)
        if result.returncode == 0:
            break
        assert result.returncode == 75, result.stderr.decode()
        observed = case['check']()
        if observed['stage'] == 'prepared':
            assert not observed['missing'] and not observed['conflicts']
        finished = prepare(case)
        setup = case['dirs']['setup']
        assert finished['stage'] == 'prepared' and finished['idempotent']
        assert (setup / 'authority/issuer.pub').read_bytes() == ISSUER
        assert not list(setup.glob('.authority*')) and not list(setup.rglob('issuer.key'))
        fault += 1
    assert fault - 1 >= 4


# ── roles must not be mixed on one instance ──────────────────────────────────

def test_worker_role_refuses_an_instance_that_holds_control_plane_keys(tmp_path):
    prepare(instance(tmp_path))
    before = tree(tmp_path / 'security')
    case = worker(tmp_path)
    report = case['check']()
    assert report['blocked'] and 'role_mismatch' in report['conflicts']
    assert case['run']('prepare').returncode == 1
    assert tree(tmp_path / 'security') == before


def test_control_plane_role_refuses_a_worker_instance(tmp_path):
    prepare(worker(tmp_path))
    before = tree(tmp_path / 'security')
    case = instance(tmp_path)
    assert case['check']()['blocked']
    assert case['run']('prepare').returncode == 1
    assert tree(tmp_path / 'security') == before


def test_a_worker_cannot_trust_other_workers(tmp_path):
    case = worker(tmp_path)
    prepare(case)
    result = case['run']('trust-worker', stdin=bytes(32), payload_kind='worker_key', worker_key_id='worker-b')
    assert result.returncode == 1
    assert not (case['dirs']['setup'] / 'api').exists()


# ── enroll ───────────────────────────────────────────────────────────────────

def test_worker_registers_once_and_installs_both_identity_copies(tmp_path):
    case = worker(tmp_path)
    prepare(case)
    result, report = enroll(case, allow_register=True)
    assert result.returncode == 0 and report['stage'] == 'enrolled'
    host = json.loads((case['dirs']['setup'] / 'host/identity.json').read_text())
    agent = json.loads((case['dirs']['agent'] / 'identity.json').read_text())
    assert host == agent and host['id'] == AGENT_ID and 'token' not in host
    again, report = enroll(case, allow_register=True)
    assert again.returncode == 0 and report['idempotent']
    assert sum('agent register' in line for line in invoke_log(case['log'])) == 1


# ── settings and stack selection ─────────────────────────────────────────────

WORKER_ENV = {'SYSBOX_AGENT_ID': 'worker-a', 'SYSBOX_AGENT_API': 'http://10.0.0.1:39876',
              'SYSBOX_AGENT_STATE_BACKEND': 'postgres://w:p@10.0.0.1:35432/sysbox?topology={topology}'}


def test_worker_settings_come_only_from_explicit_values():
    settings = sysbox_setup.worker_settings(WORKER_ENV | {'SYSBOX_API_TOKEN': 'once'})
    assert settings == {'agent_id': 'worker-a', 'api_url': 'http://10.0.0.1:39876',
                        'backend': WORKER_ENV['SYSBOX_AGENT_STATE_BACKEND'], 'workers': (),
                        'substrates': 'docker', 'token': 'once', 'role': 'worker'}


@pytest.mark.parametrize('change', [
    {'SYSBOX_AGENT_ID': ''}, {'SYSBOX_AGENT_API': ''}, {'SYSBOX_AGENT_STATE_BACKEND': ''},
    {'SYSBOX_AGENT_API': 'http://10.0.0.1:39876/?x=1'}, {'SYSBOX_AGENT_ID': '../x'},
    {'SYSBOX_WORKER_AGENT_IDS': 'worker-b'},
])
def test_worker_settings_have_no_defaults_to_fall_back_on(change):
    with pytest.raises(ValueError):
        sysbox_setup.worker_settings(WORKER_ENV | change)


def env_file(tmp_path, *lines):
    path = tmp_path / 'instance.env'
    path.write_text('\n'.join(('COMPOSE_PROJECT_NAME=sfw', f'SYSFIELD_DATA_DIR={tmp_path / "data"}', *lines)) + '\n')
    return path


def test_node_role_selects_the_worker_stack(tmp_path):
    ctx = resolve_instance(project=None, env_file=env_file(tmp_path, 'SYSFIELD_NODE_ROLE=worker'),
                           caller_cwd=tmp_path, environ={})
    assert ctx.role == 'worker'
    argv = compose.compose_argv(ctx, args=['config'])
    assert [argv[i + 1] for i, item in enumerate(argv) if item == '-f'] == [str(ROOT / 'deploy/worker/compose.yaml')]


def test_default_role_keeps_the_single_stack(tmp_path):
    ctx = resolve_instance(project=None, env_file=env_file(tmp_path), caller_cwd=tmp_path, environ={})
    assert ctx.role == 'control'
    argv = compose.compose_argv(ctx, args=['config'])
    assert [argv[i + 1] for i, item in enumerate(argv) if item == '-f'] == [str(ROOT / 'deploy/compose.yaml')]


def test_unknown_node_role_is_rejected(tmp_path):
    with pytest.raises(ValueError):
        resolve_instance(project=None, env_file=env_file(tmp_path, 'SYSFIELD_NODE_ROLE=gateway'),
                         caller_cwd=tmp_path, environ={})


# ── the worker stack: execution-host services only ──────────────────────────

def stacks():
    base = yaml.safe_load((ROOT / 'deploy/compose.yaml').read_text())['services']
    worker = yaml.safe_load((ROOT / 'deploy/worker/compose.yaml').read_text())['services']
    return base, worker


def test_worker_stack_contains_only_execution_host_services():
    assert sorted(stacks()[1]) == ['access', 'observation-consumer', 'observation-reader', 'resource-exporter',
                                   'sysbox-agent', 'sysbox-host', 'tetragon']


@pytest.mark.parametrize('name', ['sysbox-host', 'sysbox-agent', 'access'])
def test_worker_service_matches_the_single_stack_definition(name):
    base, worker = stacks()
    # A worker never builds from source and has no optional tiers.
    expected = {key: value for key, value in base[name].items() if key not in ('profiles', 'build')}
    actual = dict(worker[name])
    if 'build' in base[name]:
        assert actual.pop('image') == '${SYSFIELD_IMAGE:?set the backend release image}'
        del expected['image']
    # Only dependencies on services that exist on a worker carry over.
    expected['depends_on'] = {dep: cond for dep, cond in expected.get('depends_on', {}).items() if dep in worker}
    if not expected['depends_on']:
        del expected['depends_on']
    assert actual == expected


def test_worker_observation_source_matches_the_single_stack_definition():
    base, worker = stacks()
    # Still optional through the observe profile; only the policy path differs,
    # because Compose resolves it relative to the stack file's directory.
    expected = dict(base['tetragon'])
    expected['volumes'] = [volume.replace('./config/tetragon/', '../config/tetragon/') for volume in expected['volumes']]
    assert worker['tetragon'] == expected
    assert (ROOT / 'deploy/worker' / '../config/tetragon/tracingpolicy.yaml').is_file()


def test_worker_consumer_feeds_the_control_plane_ingest_with_the_link_token_only():
    base, worker = stacks()
    expected = dict(base['observation-consumer'])
    actual = dict(worker['observation-consumer'])
    assert actual.pop('image') == '${SYSFIELD_IMAGE:?set the backend release image}'
    for key in ('image', 'build'):
        expected.pop(key)
    # The control plane is another host: no start-order dependency on its services,
    # and no shared volume holding its observation service identity.
    expected.pop('depends_on')
    assert actual.pop('depends_on') == {'tetragon': {'condition': 'service_started'}}
    expected['volumes'] = [v for v in expected['volumes'] if 'observation-identity' not in v]
    environment, worker_environment = dict(expected.pop('environment')), dict(actual.pop('environment'))
    assert actual == expected
    ingest = '${SYSFIELD_OBSERVATION_INGEST_URL:?set the control plane ingest URL}'
    assert worker_environment.pop('SYSFIELD_URL') == ingest
    assert worker_environment.pop('SYSFIELD_LOKI_URL') == ingest + '/loki/api/v1/push'
    assert worker_environment.pop('SYSFIELD_OBSERVATION_LINK_TOKEN').startswith('${SYSFIELD_OBSERVATION_LINK_TOKEN:?')
    for name in ('SYSFIELD_URL', 'SYSFIELD_LOKI_URL', 'SYSFIELD_OBSERVATION_TOKEN_FILE'):
        environment.pop(name)
    assert worker_environment == environment


def test_worker_archive_reader_is_read_only_and_unprivileged():
    _, worker = stacks()
    reader = worker['observation-reader']
    assert reader['entrypoint'] == ['sysfield-observation-reader'] and reader['profiles'] == ['observe']
    assert reader['read_only'] is True and reader['cap_drop'] == ['ALL']
    assert 'no-new-privileges:true' in reader['security_opt'] and not reader.get('privileged')
    assert all(volume.endswith(':ro') for volume in reader['volumes']) and 'docker.sock' not in str(reader['volumes'])
    assert any('/campaigns:/data/campaigns:ro' in volume for volume in reader['volumes'])
    assert reader['environment']['SYSFIELD_OBSERVATION_LINK_TOKEN'].startswith('${SYSFIELD_OBSERVATION_LINK_TOKEN:?')
    # Published only on an address the operator names, never on every interface by default.
    assert reader['ports'] == ['${SYSFIELD_OBSERVATION_LINK_HOST_ADDR:?set the management address}:'
                               '${SYSFIELD_OBSERVATION_LINK_HOST_PORT:-39883}:39883']


def test_gateway_receives_the_worker_links():
    gateway = stacks()[0]['gateway']['environment']
    assert gateway['SYSFIELD_OBSERVATION_WORKERS_JSON'] == '${SYSFIELD_OBSERVATION_WORKERS_JSON:-}'


def test_worker_inventory_service_has_no_control_database_or_sysbox_credentials():
    base, worker = stacks()
    service = worker['resource-exporter']
    assert service['entrypoint'] == base['resource-exporter']['entrypoint']
    assert service['volumes'] == ['/var/run/docker.sock:/var/run/docker.sock:ro']
    assert not {'SYSFIELD_DATABASE_URL', 'SYSBOX_API_TOKEN', 'SYSBOX_URL'} & set(service.get('environment', {}))
    assert 'depends_on' not in service
    # Reachable from the control plane only through an explicitly chosen address.
    assert service['ports'] == ['${SYSFIELD_INVENTORY_HOST_ADDR:?set the management address}:'
                                '${SYSFIELD_INVENTORY_HOST_PORT:-39892}:39892']


def test_worker_stack_asks_for_no_control_plane_secret():
    text = (ROOT / 'deploy/worker/compose.yaml').read_text()
    for name in ('SYSFIELD_MASTER_KEY', 'SYSFIELD_DATABASE_URL', 'SYSFIELD_POSTGRES', 'SYSBOX_API_TOKEN',
                 'issuer.key', 'sysbox-security/api'):
        assert name not in text, name


def test_controller_receives_the_multi_host_settings():
    api = stacks()[0]['api']['environment']
    assert api['SYSFIELD_GATEWAYS_JSON'] == '${SYSFIELD_GATEWAYS_JSON:-}'
    assert api['SYSFIELD_SUBNET_INVENTORY_URLS'] == '${SYSFIELD_SUBNET_INVENTORY_URLS:-}'
    assert api['SYSFIELD_SYSBOX_WORKERS_JSON'] == '${SYSFIELD_SYSBOX_WORKERS_JSON:-}'


def test_cli_forwards_the_issuer_public_key_to_prepare(monkeypatch, tmp_path):
    import sys
    import sysfield
    key = tmp_path / 'issuer.pub'
    key.write_bytes(ISSUER)
    commands = []
    monkeypatch.setattr(sysfield, '_run', commands.append)
    monkeypatch.setattr(sys, 'argv', ['sysfield', 'sysbox', 'prepare', '--issuer-public-key', str(key),
                                      '--env-file', str(tmp_path / 'worker.env')])
    sysfield.main()
    assert commands[0][2:] == ['prepare', '--env-file', str(tmp_path / 'worker.env'), '--issuer-public-key', str(key)]
