"""The worker stack: one execution host with a complete Sysbox of its own.

A worker shares no Sysbox database, signing key or agent registry with the
control plane or another worker. The control plane reaches its Sysbox API,
access gateway, subnet inventory and observation reader on the management
address, and places topologies on it by name.
"""
from __future__ import annotations

import sys
from pathlib import Path

import pytest
import yaml

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'scripts'))

import compose  # noqa: E402
import sysbox_setup  # noqa: E402
from instance import resolve_instance  # noqa: E402


def env_file(tmp_path, *lines):
    path = tmp_path / 'instance.env'
    path.write_text('\n'.join(('COMPOSE_PROJECT_NAME=sfw', f'SYSFIELD_DATA_DIR={tmp_path / "data"}', *lines)) + '\n')
    return path


def stacks():
    base = yaml.safe_load((ROOT / 'deploy/compose.yaml').read_text())['services']
    worker = yaml.safe_load((ROOT / 'deploy/worker/compose.yaml').read_text())['services']
    return base, worker


# ── role selects the stack, nothing else ────────────────────────────────────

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


# ── a complete Sysbox per worker ────────────────────────────────────────────

def test_worker_stack_is_an_execution_host_with_its_own_sysbox():
    assert sorted(stacks()[1]) == ['access', 'blackbox', 'observation-consumer', 'observation-reader', 'resource-exporter',
                                   'sysbox-agent', 'sysbox-api', 'sysbox-host', 'sysbox-postgres', 'tetragon']


def test_worker_blackbox_probes_from_the_host_listens_only_on_the_management_address_and_always_runs():
    box = stacks()[1]['blackbox']
    assert box['network_mode'] == 'host' and 'profiles' not in box, 'the service probe is not an optional tier'
    assert 'privileged' not in box and 'cap_add' not in box, 'it needs the host network, nothing more'
    assert box['command'][0] == '--config.file=/etc/blackbox_exporter/config.yml', \
        'a command replaces the image CMD, so the config path has to be restated or the exporter exits at start'
    (listen,) = [arg for arg in box['command'] if arg.startswith('--web.listen-address=')]
    assert listen.startswith('--web.listen-address=') and 'SYSBOX_API_HOST_ADDR' in listen, \
        'a missing explicit address falls back to the management address, never to every interface'
    assert not listen.startswith('--web.listen-address=:') and '0.0.0.0' not in listen


@pytest.mark.parametrize('name', ['sysbox-postgres', 'sysbox-host', 'sysbox-agent', 'access'])
def test_worker_service_matches_the_single_stack_definition(name):
    base, worker = stacks()
    # A worker never builds from source and has no optional tiers.
    expected = {key: value for key, value in base[name].items() if key not in ('profiles', 'build')}
    actual = dict(worker[name])
    if 'build' in base[name]:
        assert actual.pop('image') == '${SYSFIELD_IMAGE:?set the backend release image}'
        del expected['image']
    expected['depends_on'] = {dep: cond for dep, cond in expected.get('depends_on', {}).items() if dep in worker}
    if not expected['depends_on']:
        del expected['depends_on']
    assert actual == expected


def test_worker_sysbox_api_is_the_single_stack_service_on_an_address_the_operator_names():
    base, worker = stacks()
    expected, actual = dict(base['sysbox-api']), dict(worker['sysbox-api'])
    # The control plane is the only client. Publishing on every interface, the
    # single-host default, would expose topology control on the contestant network.
    assert actual.pop('ports') == ['${SYSBOX_API_HOST_ADDR:?set the management address}:${SYSBOX_API_HOST_PORT:-39876}:9876']
    expected.pop('ports')
    expected.pop('profiles')
    assert actual == expected


def test_worker_sysbox_database_is_reachable_from_this_host_only():
    _, worker = stacks()
    assert worker['sysbox-postgres']['ports'] == ['${SYSBOX_POSTGRES_HOST_ADDR:-127.0.0.1}:${SYSBOX_POSTGRES_HOST_PORT:-35432}:5432']
    volumes = yaml.safe_load((ROOT / 'deploy/worker/compose.yaml').read_text())['volumes']
    assert 'sysbox-postgres-data' in volumes


def test_worker_sysbox_starts_in_dependency_order():
    _, worker = stacks()
    assert worker['sysbox-api']['depends_on'] == {'sysbox-postgres': {'condition': 'service_healthy'}}
    assert worker['sysbox-host']['depends_on'] == {'sysbox-api': {'condition': 'service_started'}}
    assert worker['sysbox-agent']['depends_on'] == {'sysbox-host': {'condition': 'service_healthy'}}


def test_a_host_that_is_not_an_execution_host_runs_no_sysbox():
    base, _ = stacks()
    # `access` marks this host as an execution host. A control plane whose
    # environments all run on workers needs none of the four Sysbox services.
    for name in ('sysbox-postgres', 'sysbox-api', 'sysbox-host', 'sysbox-agent', 'access'):
        assert base[name]['profiles'] == ['access'], name
    for name, service in base.items():
        if 'access' not in service.get('profiles', []):
            assert not {'sysbox-api', 'sysbox-postgres'} & set(service.get('depends_on', {})), name


def test_worker_stack_holds_no_control_plane_secret():
    text = (ROOT / 'deploy/worker/compose.yaml').read_text()
    for name in ('SYSFIELD_MASTER_KEY', 'SYSFIELD_DATABASE_URL', 'SYSFIELD_POSTGRES', 'SYSBOX_AGENT_STATE_BACKEND',
                 'SYSFIELD_SYSBOX_WORKERS_JSON', 'SYSFIELD_GATEWAYS_JSON'):
        assert name not in text, name


# ── observation and inventory on the worker ─────────────────────────────────

def test_worker_observation_source_matches_the_single_stack_definition():
    base, worker = stacks()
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
    assert reader['ports'] == ['${SYSFIELD_OBSERVATION_LINK_HOST_ADDR:?set the management address}:'
                               '${SYSFIELD_OBSERVATION_LINK_HOST_PORT:-39883}:39883']


def test_worker_inventory_service_has_no_control_database_or_sysbox_credentials():
    base, worker = stacks()
    service = worker['resource-exporter']
    assert service['entrypoint'] == base['resource-exporter']['entrypoint']
    assert service['volumes'] == ['/var/run/docker.sock:/var/run/docker.sock:ro']
    assert not {'SYSFIELD_DATABASE_URL', 'SYSBOX_API_TOKEN', 'SYSBOX_URL'} & set(service.get('environment', {}))
    assert 'depends_on' not in service
    assert service['ports'] == ['${SYSFIELD_INVENTORY_HOST_ADDR:?set the management address}:'
                                '${SYSFIELD_INVENTORY_HOST_PORT:-39892}:39892']


# ── the control plane's view of its workers ─────────────────────────────────

def test_controller_receives_the_worker_registry_and_per_worker_settings():
    api = stacks()[0]['api']['environment']
    assert api['SYSFIELD_SYSBOX_WORKERS_JSON'] == '${SYSFIELD_SYSBOX_WORKERS_JSON:-}'
    assert api['SYSFIELD_GATEWAYS_JSON'] == '${SYSFIELD_GATEWAYS_JSON:-}'
    assert api['SYSFIELD_SUBNET_INVENTORY_URLS'] == '${SYSFIELD_SUBNET_INVENTORY_URLS:-}'


def test_gateway_receives_the_worker_links():
    gateway = stacks()[0]['gateway']['environment']
    assert gateway['SYSFIELD_OBSERVATION_WORKERS_JSON'] == '${SYSFIELD_OBSERVATION_WORKERS_JSON:-}'


# ── no Sysbox trust crosses hosts ───────────────────────────────────────────

def test_every_sysbox_trusts_exactly_its_own_host():
    configs = sysbox_setup.configurations({'host_backend': 'postgres://local'}, 'worker-a')
    api = yaml.safe_load(configs['api/sysbox.yaml'])
    assert api['api']['execution_grant']['host_public_key_files'] == {'worker-a': '/etc/sysbox-api/host.pub'}
    # A worker prepares the same three files as any single host: it has its own API.
    assert sorted(configs) == ['api/sysbox.yaml', 'host/sysbox.yaml', 'worker/agent.yaml']


def test_setup_tool_has_no_cross_host_key_exchange():
    source = (ROOT / 'scripts/sysbox_setup.py').read_text() + (ROOT / 'scripts/sysfield.py').read_text()
    for name in ('trust-worker', 'issuer-public-key', 'SYSBOX_WORKER_AGENT_IDS'):
        assert name not in source, name
    assert 'SYSBOX_WORKER_AGENT_IDS' not in (ROOT / '.env.example').read_text()


def test_worker_bundle_carries_the_setup_tool_and_worker_stack_only():
    import io
    import tarfile
    import worker_bundle
    names = tarfile.open(fileobj=io.BytesIO(worker_bundle.build()), mode='r:gz').getnames()
    assert 'deploy/worker/compose.yaml' in names and 'scripts/sysbox_setup.py' in names
    assert 'deploy/config/sysbox/sysbox.yaml' in names
    assert 'deploy/compose.yaml' not in names and not [name for name in names if name.startswith(('services/', 'campaigns/'))]
