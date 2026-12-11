"""Initialization classification and resumable publishing.

These tests execute the same POSIX step the deployment runs, with a temporary
instance root and a fake `sysbox` binary. Each persistent write boundary is
interrupted, then the next run must re-classify and converge without replacing
evidence or registering a second identity.
"""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys

import pytest
import yaml

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'scripts'))
import sysbox_setup

AGENT_ID = 'local-docker'
API_URL = 'http://127.0.0.1:39876'
TOKEN = 'fixture-admin-token-must-not-leak'

FAKE_SYSBOX = '''#!/bin/sh
set -eu
: "${SYSBOX_LOG:?}"
printf '%s\\n' "$*" >> "$SYSBOX_LOG"
if [ "$1" = init ]; then
  dir=
  while [ $# -gt 0 ]; do
    case "$1" in
      --authority-dir) dir=$2; shift 2 ;;
      *) shift ;;
    esac
  done
  [ -n "$dir" ]
  mkdir -p "$dir"
  printf 'issuer-private-fixture\\n' > "$dir/issuer.key"
  printf 'host-private-fixture\\n' > "$dir/host.key"
  printf 'issuer-public-fixture\\n' > "$dir/issuer.pub"
  printf 'host-public-fixture\\n' > "$dir/host.pub"
  chmod 600 "$dir/issuer.key" "$dir/host.key"
  chmod 644 "$dir/issuer.pub" "$dir/host.pub"
  exit 0
fi
if [ "$1" = agent ] && [ "$2" = register ]; then
  shift 2
  id=; api=; path=
  while [ $# -gt 0 ]; do
    case "$1" in
      --api) api=$2; shift 2 ;;
      --id) id=$2; shift 2 ;;
      --identity) path=$2; shift 2 ;;
      *) shift 2 ;;
    esac
  done
  [ -n "$id" ] && [ -n "$api" ] && [ -n "$path" ]
  if [ "${SYSBOX_FAIL_REGISTER:-0}" = 1 ]; then exit 1; fi
  printf '{\\n  "id": "%s",\\n  "api_url": "%s",\\n  "secret": "fixture-secret-must-not-leak",\\n  "capabilities": ["docker"]\\n}\\n' "$id" "$api" > "$path"
  exit 0
fi
exit 1
'''


def write_configs(root: Path) -> tuple[dict[str, bytes], bytes]:
    configs = sysbox_setup.configurations({'host_backend': 'postgres://fixture:fixture-secret-db@127.0.0.1:35432/sysbox'}, AGENT_ID)
    payload = sysbox_setup.archive({name: (data, 0o444 if name.startswith('worker/') else 0o600, 0)
                                   for name, data in configs.items()})
    return configs, payload


def instance(tmp_path: Path):
    dirs = {'setup': tmp_path / 'security', 'agent': tmp_path / 'agent',
            'sysbox': tmp_path / 'sysbox', 'host': tmp_path / 'host', 'socket': tmp_path / 'socket'}
    bin_dir = tmp_path / 'bin'
    bin_dir.mkdir()
    fake = bin_dir / 'sysbox'
    fake.write_text(FAKE_SYSBOX)
    fake.chmod(0o755)
    log = tmp_path / 'sysbox.log'
    configs, payload = write_configs(tmp_path)
    expected = {name: hashlib.sha256(data).hexdigest() for name, data in configs.items()}

    def env(action: str, *, payload_kind: str = 'none', fault: int = 0, allow_register: bool = False,
            identity_source: str = '', fail_register: bool = False) -> dict[str, str]:
        base = dict(os.environ)
        base.update({
            'PATH': str(bin_dir) + os.pathsep + base.get('PATH', ''),
            'SYSBOX_LOG': str(log),
            'SYSBOX_FAIL_REGISTER': '1' if fail_register else '0',
            'SETUP': str(dirs['setup']), 'AGENT_HOME': str(dirs['agent']),
            'SYSBOX_HOME': str(dirs['sysbox']), 'HOST_HOME': str(dirs['host']),
            'SOCKET_DIR': str(dirs['socket']),
            'ACTION': action, 'PAYLOAD': payload_kind,
            'ALLOW_REGISTER': '1' if allow_register else '0',
            'AGENT_ID': AGENT_ID, 'API_URL': API_URL,
            'AGENT_ID_RE': __import__('re').escape(AGENT_ID),
            'API_URL_RE': __import__('re').escape(API_URL),
            'SUBSTRATES': 'docker',
            'EXPECTED_API_CONFIG_SHA256': expected['api/sysbox.yaml'],
            'EXPECTED_HOST_CONFIG_SHA256': expected['host/sysbox.yaml'],
            'EXPECTED_AGENT_CONFIG_SHA256': expected['worker/agent.yaml'],
            'IDENTITY_SOURCE': identity_source,
            'SYSBOX_SETUP_FAULT_AFTER': str(fault),
            'OWNER_UID': str(os.getuid()), 'OWNER_GID': str(os.getgid()),
            'WORKER_UID': str(os.getuid()), 'WORKER_GID': str(os.getgid()),
        })
        return base

    def run(action: str, *, stdin: bytes = b'', **kwargs) -> subprocess.CompletedProcess:
        if action in ('prepare', 'reconfigure'):
            stdin = payload
            kwargs['payload_kind'] = 'config'
        return subprocess.run(['sh', '-c', sysbox_setup.STEP_SCRIPT], input=stdin, env=env(action, **kwargs),
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=False)

    def check(**kwargs) -> dict:
        kwargs.setdefault('payload_kind', 'none')
        result = run('check', **kwargs)
        return sysbox_setup.parse_report(result.stdout.decode()) | {'exit_code': result.returncode}

    dirs['setup'].mkdir(mode=0o700)
    return {'dirs': dirs, 'run': run, 'check': check, 'payload': payload, 'log': log,
            'configs': configs, 'expected': expected, 'env': env}


def invoke_log(log: Path) -> list[str]:
    return log.read_text().splitlines() if log.exists() else []


def prepare(instance, **kwargs):
    result = instance['run']('prepare', **kwargs)
    if result.returncode == 75:
        return result
    report = sysbox_setup.parse_report(result.stdout.decode())
    assert result.returncode == 0, (report, result.stderr.decode())
    return report


def enroll(instance, **kwargs):
    result = instance['run']('enroll', stdin=(TOKEN + '\n').encode(), **kwargs)
    report = sysbox_setup.parse_report(result.stdout.decode())
    return result, report


def test_check_fresh_is_read_only(tmp_path):
    # The real check short-circuits before touching Docker when both roots are absent.
    env = dict(os.environ, ACTION='check', SETUP=str(tmp_path / 'security'), AGENT_HOME=str(tmp_path / 'agent'))
    result = subprocess.run(['sh', '-c', sysbox_setup.STEP_SCRIPT], env=env, capture_output=True, text=True)
    assert result.returncode == 0
    report = sysbox_setup.parse_report(result.stdout)
    assert report['stage'] == 'fresh' and 'prepare' in report['actions']
    assert not (tmp_path / 'security').exists()
    assert not (tmp_path / 'agent').exists()


def test_prepare_is_idempotent_and_uses_one_authority(tmp_path):
    case = instance(tmp_path)
    first = prepare(case)
    assert first['stage'] == 'prepared' and first['idempotent']
    authority = {name: (case['dirs']['setup'] / 'authority' / name).read_bytes()
                 for name in ('issuer.key', 'host.key', 'issuer.pub', 'host.pub')}
    second = prepare(case)
    assert second['idempotent'] and second['stage'] == 'prepared'
    assert invoke_log(case['log']).count('init --authority-dir ' + str(case['dirs']['setup'] / 'authority')) == 1
    for name, value in authority.items():
        assert (case['dirs']['setup'] / 'authority' / name).read_bytes() == value


def test_interruption_at_every_write_boundary_converges_without_early_success(tmp_path):
    total = None
    fault = 1
    while True:
        root = tmp_path / f'fault-{fault}'
        root.mkdir()
        case = instance(root)
        result = case['run']('prepare', fault=fault)
        if result.returncode == 0:
            total = fault - 1
            break
        assert result.returncode == 75, result.stderr.decode()
        # A marker or report must never claim success before all files are complete.
        observed = case['check']()
        if observed['stage'] in ('prepared', 'enrolled'):
            assert not observed['missing'] and not observed['conflicts']
        # The next run re-classifies and finishes; no second authority is created.
        finished = prepare(case)
        assert finished['stage'] == 'prepared' and finished['idempotent']
        assert invoke_log(case['log']).count(
            'init --authority-dir ' + str(case['dirs']['setup'] / 'authority')) <= 1
        fault += 1
    assert total and total >= 5


def test_host_installed_worker_missing_is_filled_without_identity_change(tmp_path):
    case = instance(tmp_path)
    prepare(case)
    result, first = enroll(case, allow_register=True)
    assert result.returncode == 0 and first['stage'] == 'enrolled'
    host = case['dirs']['setup'] / 'host/identity.json'
    worker = case['dirs']['agent'] / 'identity.json'
    original = host.read_bytes()
    assert worker.read_bytes() == original
    worker.unlink()
    observed = case['check']()
    assert observed['stage'] == 'identity_partial' and 'install_identity_copy' in observed['actions']
    result, second = enroll(case, allow_register=True)
    assert result.returncode == 0 and second['stage'] == 'enrolled'
    assert host.read_bytes() == original and worker.read_bytes() == original
    assert len([line for line in invoke_log(case['log']) if 'agent register' in line]) == 1


def test_two_consistent_identities_are_idempotent_and_never_reregister(tmp_path):
    case = instance(tmp_path)
    prepare(case)
    _, first = enroll(case, allow_register=True)
    _, second = enroll(case, allow_register=True)
    assert first['stage'] == second['stage'] == 'enrolled'
    assert second['idempotent']
    assert len([line for line in invoke_log(case['log']) if 'agent register' in line]) == 1


@pytest.mark.parametrize('damage,expected', [
    ('worker_truncated', 'identity_mismatch'),
    ('config_drift', 'configuration_drift_api'),
    ('authority_incomplete', 'authority_incomplete'),
    ('derived_mismatch', 'derived_mismatch_api_issuer_key'),
])
def test_conflicts_are_reported_and_never_overwritten(tmp_path, damage, expected):
    case = instance(tmp_path)
    prepare(case)
    enroll(case, allow_register=True)
    setup = case['dirs']['setup']
    if damage == 'worker_truncated':
        (case['dirs']['agent'] / 'identity.json').write_text('{"id": "local-docker"')
    elif damage == 'config_drift':
        config = setup / 'api/sysbox.yaml'
        config.write_text(config.read_text() + ' ')
    elif damage == 'authority_incomplete':
        (setup / 'authority/issuer.pub').unlink()
    elif damage == 'derived_mismatch':
        (setup / 'api/issuer.key').write_text('different-material')
    before = {path: path.read_bytes() for path in setup.rglob('*') if path.is_file()}
    observed = case['check']()
    assert observed['blocked'] and expected in observed['conflicts']
    # Re-running the write path must not replace the original evidence.
    result = case['run']('prepare')
    assert result.returncode != 0
    after = {path: path.read_bytes() for path in setup.rglob('*') if path.is_file()}
    for path, content in before.items():
        assert after[path] == content


def install_stale_host_config(case) -> Path:
    # A config published before an operator override changed the generated one.
    config = case['dirs']['setup'] / 'host/sysbox.yaml'
    config.write_bytes(b'{"providers": {"docker": {"enabled": true}}}')
    config.chmod(0o600)
    return config


def test_reconfigure_republishes_only_drifted_config(tmp_path):
    case = instance(tmp_path)
    prepare(case)
    enroll(case, allow_register=True)
    config = install_stale_host_config(case)
    stale = hashlib.sha256(config.read_bytes()).hexdigest()
    setup = case['dirs']['setup']
    kept = {path: path.read_bytes() for path in [*setup.rglob('*'), *case['dirs']['agent'].rglob('*')]
            if path.is_file() and path != config}
    observed = case['check']()
    assert observed['blocked'] and observed['actions'] == ['reconfigure']

    result = case['run']('reconfigure')
    report = sysbox_setup.parse_report(result.stdout.decode())
    assert result.returncode == 0, (report, result.stderr.decode())
    assert report['stage'] == 'enrolled' and not report['blocked']
    assert config.read_bytes() == case['configs']['host/sysbox.yaml']
    assert oct(config.stat().st_mode & 0o777) == '0o600'
    assert sysbox_setup.replaced_configs(result.stdout.decode()) == [
        f"host/sysbox.yaml old={stale} new={case['expected']['host/sysbox.yaml']}"]
    for path, content in kept.items():
        assert path.read_bytes() == content
    assert len([line for line in invoke_log(case['log']) if 'agent register' in line]) == 1
    assert not case['check']()['blocked']


def test_reconfigure_without_drift_changes_nothing(tmp_path):
    case = instance(tmp_path)
    prepare(case)
    before = {path: path.stat().st_mtime_ns for path in case['dirs']['setup'].rglob('*')
              if path.is_file() and path.name != '.bootstrap.lock'}
    result = case['run']('reconfigure')
    assert result.returncode == 0
    assert not sysbox_setup.replaced_configs(result.stdout.decode())
    for path, mtime in before.items():
        assert path.stat().st_mtime_ns == mtime


@pytest.mark.parametrize('damage,expected', [
    ('derived_mismatch', 'derived_mismatch_api_issuer_key'),
    ('unprepared', 'preparation_incomplete'),
])
def test_reconfigure_refuses_anything_but_config_drift(tmp_path, damage, expected):
    case = instance(tmp_path)
    setup = case['dirs']['setup']
    if damage == 'unprepared':
        (setup / 'host').mkdir()
        install_stale_host_config(case)
    else:
        prepare(case)
        install_stale_host_config(case)
        (setup / 'api/issuer.key').write_text('different-material')
    before = {path: path.read_bytes() for path in setup.rglob('*') if path.is_file()}
    result = case['run']('reconfigure')
    report = sysbox_setup.parse_report(result.stdout.decode())
    assert result.returncode == 1 and expected in report['conflicts']
    assert 'reconfigure' not in case['check']()['actions']
    after = {path: path.read_bytes() for path in setup.rglob('*') if path.is_file()}
    for path, content in before.items():
        assert after[path] == content


def test_reconfigure_refuses_while_sysbox_services_run(monkeypatch):
    class Result:
        stdout = 'sysfield-match\nsysbox-postgres\nsysbox-host\n'
    calls = []
    monkeypatch.setattr(sysbox_setup, 'run', lambda ctx, *args, **kwargs: calls.append(args) or Result())
    assert sysbox_setup.running_sysbox_services(object()) == ['sysbox-host']
    assert calls == [('ps', '--status', 'running', '--status', 'restarting', '--services')]


def test_lost_registration_does_not_trigger_blind_reregistration(tmp_path):
    case = instance(tmp_path)
    prepare(case)
    result, report = enroll(case, allow_register=True, fail_register=True)
    assert result.returncode == 1 and report['stage'] == 'registration_unknown' and report['blocked']
    assert len([line for line in invoke_log(case['log']) if 'agent register' in line]) == 1
    # The intent marker makes the next run refuse to register again.
    result, report = enroll(case, allow_register=True)
    assert result.returncode == 1 and report['stage'] == 'registration_unknown'
    assert len([line for line in invoke_log(case['log']) if 'agent register' in line]) == 1


def test_complete_local_credential_from_interrupted_save_is_promoted(tmp_path):
    case = instance(tmp_path)
    prepare(case)
    enrollment = case['dirs']['setup'] / 'enrollment'
    enrollment.mkdir()
    (enrollment / 'registration-intent').write_text(f'agent={AGENT_ID}\napi={API_URL}\n')
    (enrollment / 'identity.inprogress').write_text(json.dumps(
        {'id': AGENT_ID, 'api_url': API_URL, 'secret': 'fixture-secret-must-not-leak'}, indent=2) + '\n')
    result, report = enroll(case, allow_register=True)
    assert result.returncode == 0 and report['stage'] == 'enrolled'
    assert not [line for line in invoke_log(case['log']) if 'agent register' in line]


def test_concurrent_enrollment_registers_exactly_once(tmp_path):
    case = instance(tmp_path)
    prepare(case)
    command = ['sh', '-c', sysbox_setup.STEP_SCRIPT]
    env = case['env']('enroll', allow_register=True)
    first = subprocess.Popen(command, stdin=subprocess.PIPE, env=env,
                             stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    second = subprocess.Popen(command, stdin=subprocess.PIPE, env=env,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    for process in (first, second):
        # The losing process may have observed the winner's registration marker
        # and exited without reading its stdin; writing then raises EPIPE.
        # That is the idempotent outcome, not a failure.
        try:
            process.stdin.write((TOKEN + '\n').encode())
        except BrokenPipeError:
            pass
        try:
            process.stdin.close()
        except BrokenPipeError:
            pass
        process.wait(timeout=30)
    assert first.returncode == 0 and second.returncode == 0
    assert len([line for line in invoke_log(case['log']) if 'agent register' in line]) == 1
    assert (case['dirs']['setup'] / 'host/identity.json').read_bytes() == (case['dirs']['agent'] / 'identity.json').read_bytes()


def test_concurrent_prepare_creates_one_authority_and_one_marker(tmp_path):
    case = instance(tmp_path)
    command = ['sh', '-c', sysbox_setup.STEP_SCRIPT]
    env = case['env']('prepare', payload_kind='config')
    first = subprocess.Popen(command, stdin=subprocess.PIPE, env=env,
                             stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    second = subprocess.Popen(command, stdin=subprocess.PIPE, env=env,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    for process in (first, second):
        try:
            process.stdin.write(case['payload'])
        except BrokenPipeError:
            pass  # the idempotent process exits before reading the payload
        try:
            process.stdin.close()
        except BrokenPipeError:
            pass
        process.wait(timeout=30)
    assert first.returncode == 0 and second.returncode == 0
    assert len([line for line in invoke_log(case['log']) if line.startswith('init ')]) == 1
    observed = case['check']()
    assert observed['stage'] == 'prepared'
    assert not observed['missing'] and not observed['conflicts']


def test_check_mounts_are_read_only_and_do_not_create_missing_roots(tmp_path):
    class Context:
        data_root = tmp_path
        env_file = tmp_path / '.env'
        project = 'check-mounts'
        profiles = ()

    (tmp_path / 'sysbox-security').mkdir()
    mounts = sysbox_setup.read_only_mounts(Context())
    assert 'sysbox-security' in mounts and 'sysbox-agent' not in mounts
    command = sysbox_setup.container_command(
        Context(), 'image', mounts, {'ACTION': 'check'}, network='none', read_only=True)
    volumes = [command[index + 1] for index, item in enumerate(command) if item == '-v']
    assert volumes == [f'{tmp_path}/sysbox-security:/setup:ro']
    assert not (tmp_path / 'sysbox-agent').exists()


def test_reports_and_errors_never_contain_secrets(tmp_path):
    case = instance(tmp_path)
    prepare(case)
    result, report = enroll(case, allow_register=True)
    assert result.returncode == 0
    outputs = [result.stdout.decode(), result.stderr.decode(), json.dumps(report)]
    outputs.append(json.dumps(case['check']()))
    for output in outputs:
        for secret in (TOKEN, 'fixture-secret-must-not-leak', 'fixture-secret-db', 'issuer-private-fixture'):
            assert secret not in output


def test_local_override_merges_onto_tracked_template(monkeypatch, tmp_path):
    """An operator override enables a provider without touching the template.

    The merge is recursive for mappings and replacing for everything else, so a
    deployment states only what differs from the tracked defaults.
    """
    config_root = Path(sysbox_setup.CONFIG_ROOT)
    override = config_root / 'host.local.yaml'
    if override.exists():
        pytest.skip('host.local.yaml is already present in this checkout')
    override.write_text(
        'host_supervisor:\n'
        '  allow_host_artifact_paths: true\n'
        'providers:\n'
        '  libvirt:\n'
        '    enabled: true\n'
    )
    try:
        configs = sysbox_setup.configurations({'host_backend': 'postgres://fixture/db'}, AGENT_ID)
        host = json.loads(configs['host/sysbox.yaml'])
        assert host['host_supervisor']['allow_host_artifact_paths'] is True
        assert host['providers']['libvirt']['enabled'] is True
        # The override says nothing about these, so the template must survive.
        assert host['providers']['docker']['enabled'] is True
        assert host['providers']['firecracker']['enabled'] is False
        assert host['host_supervisor']['worker_group_id'] == 32000
        assert host['state'] == {'backend': 'postgres://fixture/db'}
        # The tracked templates are untouched.
        assert yaml.safe_load((config_root / 'host.yaml').read_text())['providers']['libvirt']['enabled'] is False
    finally:
        override.unlink(missing_ok=True)


def test_local_override_rejects_non_mapping(monkeypatch):
    # The API configuration's tracked file is sysbox.yaml, so its override is
    # sysbox.local.yaml.
    override = Path(sysbox_setup.CONFIG_ROOT) / 'sysbox.local.yaml'
    if override.exists():
        pytest.skip('sysbox.local.yaml is already present in this checkout')
    override.write_text('- not\n- a mapping\n')
    try:
        with pytest.raises(ValueError, match='mapping'):
            sysbox_setup.configurations({'host_backend': 'postgres://fixture/db'}, AGENT_ID)
    finally:
        override.unlink(missing_ok=True)
