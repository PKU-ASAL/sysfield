"""CLI tests run against a local fake API; no Docker or live platform changes."""
import base64
import http.cookiejar
import importlib.util
import json
import os
import subprocess
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import lib

from tests.e2e.harness.scenario_cli import write_netscape_cookie_file


def cli(*args):
    return subprocess.run([sys.executable, str(ROOT / "scripts/sysfield.py"), *args], capture_output=True, text=True)


@pytest.fixture
def api(monkeypatch):
    monkeypatch.setenv("SYSFIELD_API_TOKEN", "cf_test_service_credential")
    requests = []

    class Handler(BaseHTTPRequestHandler):
        def do_POST(self):
            if self.headers.get('Authorization') != 'Bearer cf_test_service_credential':
                self.send_response(401)
                self.end_headers()
                return
            requests.append((self.path, json.loads(self.rfile.read(int(self.headers['Content-Length'])))))
            self.send_response(201)
            self.end_headers()
            self.wfile.write(b'{"revision_id":"sha256:test"}')

        def log_message(self, *args):
            pass

    server = ThreadingHTTPServer(('127.0.0.1', 0), Handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    yield f'http://127.0.0.1:{server.server_port}', requests
    server.shutdown()
    server.server_close()
    thread.join()


def test_directory_import_only_publishes_bundle(tmp_path, api):
    bundle = tmp_path / 'a scenario'
    (bundle / 'sysbox').mkdir(parents=True)
    content = b'\x00\xffbinary'
    (bundle / 'sysbox' / 'asset').write_bytes(content)
    (bundle / 'metadata.yaml').write_text('name: example')
    url, requests = api
    result = cli('scenario', 'import', '--dir', str(bundle), '--api-url', url)
    assert result.returncode == 0, result.stderr
    assert 'sha256:test' in result.stdout
    assert len(requests) == 1
    path, body = requests[0]
    assert path == '/v1/scenarios'
    assert base64.b64decode(body['files']['sysbox/asset']) == content
    assert 'metadata.yaml' in body['files']


def test_directory_import_via_admin_cookie_file(tmp_path):
    """The E2E import path: a session cookie file, no service token."""
    bundle = tmp_path / 'bundle'
    (bundle / 'sysbox').mkdir(parents=True)
    (bundle / 'sysbox' / 'field.sysbox.hcl').write_text('topology {}')
    jar = http.cookiejar.CookieJar()
    jar.set_cookie(http.cookiejar.Cookie(
        version=0, name='sysfield_session', value='sess-1', port=None,
        port_specified=False, domain='127.0.0.1', domain_specified=False,
        domain_initial_dot=False, path='/', path_specified=True, secure=False,
        expires=None, discard=True, comment=None, comment_url=None, rest={},
        rfc2109=False,
    ))
    cookie_file = write_netscape_cookie_file(jar, tmp_path / 'cookies.txt')
    seen = {}

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            if self.path != '/auth/session':
                self.send_response(404)
                self.end_headers()
                return
            seen['get_cookie'] = self.headers.get('Cookie', '')
            self.send_response(200)
            self.send_header('Content-Type', 'application/json')
            self.end_headers()
            self.wfile.write(b'{"user":{"id":"admin"},"csrf_token":"csrf-1"}')

        def do_POST(self):
            seen['post_path'] = self.path
            seen['origin'] = self.headers.get('Origin')
            seen['csrf'] = self.headers.get('X-CSRF-Token')
            seen['post_cookie'] = self.headers.get('Cookie', '')
            self.rfile.read(int(self.headers.get('Content-Length', '0')))
            self.send_response(201)
            self.send_header('Content-Type', 'application/json')
            self.end_headers()
            self.wfile.write(b'{"revision_id":"sha256:test"}')

        def log_message(self, *args):
            pass

    server = ThreadingHTTPServer(('127.0.0.1', 0), Handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    url = f'http://127.0.0.1:{server.server_port}'
    environment = {key: value for key, value in os.environ.items()
                   if key != 'SYSFIELD_API_TOKEN'}
    environment['SYSFIELD_COOKIE_FILE'] = str(cookie_file)
    try:
        result = subprocess.run(
            [sys.executable, str(ROOT / 'scripts/sysfield.py'), 'scenario', 'import',
             '--dir', str(bundle), '--api-url', url],
            capture_output=True, text=True, env=environment,
        )
    finally:
        server.shutdown()
        server.server_close()
        thread.join()
    assert result.returncode == 0, result.stderr
    assert 'sha256:test' in result.stdout
    assert 'sysfield_session=sess-1' in seen['get_cookie']
    assert seen['post_path'] == '/v1/scenarios'
    assert seen['origin'] == url, 'CSRF origin must be the api-url origin'
    assert seen['csrf'] == 'csrf-1'
    assert 'sysfield_session=sess-1' in seen['post_cookie']


def test_templates_and_all_import(api):
    prod = lib.SCENARIOS_ROOT / 'prod'
    templates = sorted(p.name for p in prod.iterdir() if p.is_dir())
    result = cli('scenario', 'templates')
    assert result.returncode == 0, result.stderr
    for name in templates:
        assert name in result.stdout
    url, requests = api
    result = cli('scenario', 'import', '--all', '--api-url', url)
    assert result.returncode == 0, result.stderr
    assert len(requests) == len(templates)


def test_template_import(api):
    url, requests = api
    result = cli('scenario', 'import', '-s', 'L1-struts2', '--api-url', url)
    assert result.returncode == 0, result.stderr
    assert len(requests) == 1


def test_invalid_bundle_never_contacts_api(tmp_path, api):
    url, requests = api
    result = cli('scenario', 'import', '--dir', str(tmp_path), '--api-url', url)
    assert result.returncode != 0
    assert 'sysbox' in result.stderr
    assert requests == []


def test_bundle_rejects_external_symlinks(tmp_path):
    bundle = tmp_path / 'bundle'
    (bundle / 'sysbox').mkdir(parents=True)
    private = tmp_path / 'private'
    private.write_text('private')
    (bundle / 'sysbox' / 'link').symlink_to(private)
    with pytest.raises(ValueError, match='symlink|符号链接'):
        lib.read_scenario_bundle(bundle)


def test_import_requires_exactly_one_source():
    for args in [(), ('--all', '--dir', '.'), ('--template', 'not-a-template')]:
        result = cli('scenario', 'import', *args)
        assert result.returncode != 0


def test_ops_dispatch_reuses_make(monkeypatch):
    spec = importlib.util.spec_from_file_location('sysfield_cli', ROOT / 'scripts/sysfield.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    calls = []
    monkeypatch.setattr(module, '_run', lambda command: calls.append(command))
    monkeypatch.setattr(sys, 'argv', ['sysfield', 'logs', '--service', 'web', 'api', '--tail', '20'])
    module.main()
    assert calls == [['make', '--no-print-directory', '-C', str(ROOT), 'logs', 'SERVICE=web api', 'TAIL=20']]


def _load_cli():
    spec = importlib.util.spec_from_file_location('sysfield_cli', ROOT / 'scripts/sysfield.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def test_health_accepts_instance_override(monkeypatch, tmp_path):
    module = _load_cli()
    calls = []
    monkeypatch.setattr(module, '_run', lambda command: calls.append(command))
    env_file = (tmp_path / 'instance.env').resolve()
    monkeypatch.setattr(sys, 'argv', ['sysfield', 'health', '--env-file', str(env_file),
                                      '--project', 'demo'])
    module.main()
    assert calls == [['make', '--no-print-directory', '-C', str(ROOT), 'health',
                      'PROJECT=demo', f'ENV_FILE={env_file}']]


def test_sysbox_enroll_delegates_to_identity_step(monkeypatch, tmp_path):
    module = _load_cli()
    calls = []
    monkeypatch.setattr(module, '_run', lambda command: calls.append(command))
    env_file = (tmp_path / 'instance.env').resolve()
    identity = (tmp_path / 'identity.json').resolve()
    monkeypatch.setattr(sys, 'argv', [
        'sysfield', 'sysbox', 'enroll', '--env-file', str(env_file),
        '--project', 'demo', '--identity', str(identity),
    ])
    module.main()
    assert calls == [[sys.executable, str(ROOT / 'scripts/sysbox_setup.py'), 'enroll',
                      '--env-file', str(env_file), '--project', 'demo',
                      '--identity', str(identity)]]


def test_sysbox_bootstrap_prepares_identity_before_starting_stack(monkeypatch, tmp_path):
    from types import SimpleNamespace

    module = _load_cli()
    ctx = SimpleNamespace(project='demo', env_file=(tmp_path / 'instance.env').resolve())
    events = []
    monkeypatch.setattr(module, 'resolve_instance', lambda **kwargs: ctx)
    monkeypatch.setattr(module, '_sysbox_image', lambda instance: 'ghcr.io/pku-asal/sysbox:v0.4.1')
    monkeypatch.setattr(module, '_ensure_sysbox_image',
                        lambda image, *, pull: events.append(('image', image, pull)))
    monkeypatch.setattr(module, '_run_sysbox_step',
                        lambda args, action: events.append(('sysbox', action)))
    monkeypatch.setattr(module.compose, 'preflight',
                        lambda instance, *, services: events.append(('preflight', services)))
    monkeypatch.setattr(module.compose, 'run',
                        lambda instance, *command, **kw: events.append(('compose', command)))
    monkeypatch.setattr(module, '_make_operation',
                        lambda instance, operation: events.append(('make', operation)))
    monkeypatch.setattr(sys, 'argv', [
        'sysfield', 'sysbox', 'bootstrap', '--env-file', str(ctx.env_file), '--no-pull',
    ])
    module.main()
    assert events == [
        ('image', 'ghcr.io/pku-asal/sysbox:v0.4.1', False),
        ('sysbox', 'prepare'),
        ('preflight', ('sysbox-api',)),
        ('compose', ('up', '-d', '--pull', 'never', '--wait', '--wait-timeout', '120', 'sysbox-api')),
        ('sysbox', 'enroll'),
        ('sysbox', 'check'),
        ('make', 'up'),
        ('make', 'health'),
    ]


def _worker_up_events(monkeypatch, tmp_path, fail_at=None, checks=()):
    from types import SimpleNamespace

    module = _load_cli()
    ctx = SimpleNamespace(project='demo', env_file=(tmp_path / 'worker.env').resolve())
    events = []
    monkeypatch.setattr(module, 'resolve_instance', lambda **kwargs: ctx)
    monkeypatch.setattr(module.worker_preflight, 'compose_images', lambda runner: ['be:1', 'sb:1'])
    monkeypatch.setattr(module.worker_preflight, 'pull_missing',
                        lambda run, names, *, pull, out=print: events.append(('pull', tuple(names), pull)))
    monkeypatch.setattr(module, '_worker_checks',
                        lambda instance, *, pull: events.append(('checks', pull)) or checks)

    def step(args, action):
        events.append(('sysbox', action))
        if fail_at == (action, events.count(('sysbox', action))):
            raise RuntimeError(f'{action} blocked')
    monkeypatch.setattr(module, '_run_sysbox_step', step)
    monkeypatch.setattr(module.compose, 'preflight', lambda instance, *, services: events.append(('preflight', services)))
    monkeypatch.setattr(module.compose, 'run', lambda instance, *command, **kw: events.append(('compose', command)))
    monkeypatch.setattr(sys, 'argv', ['sysfield', 'worker', 'up', '--env-file', str(ctx.env_file), '--no-pull'])
    return module, events


def test_worker_up_runs_the_guides_five_steps_in_order_and_checks_first(monkeypatch, tmp_path):
    module, events = _worker_up_events(monkeypatch, tmp_path)
    module.main()
    assert events == [
        ('pull', ('be:1', 'sb:1'), False),
        ('checks', False),
        ('sysbox', 'check'),
        ('sysbox', 'prepare'),
        ('preflight', ('sysbox-postgres', 'sysbox-api')),
        ('compose', ('up', '-d', '--pull', 'never', '--wait', '--wait-timeout', '120', 'sysbox-postgres', 'sysbox-api')),
        ('sysbox', 'enroll'),
        ('sysbox', 'check'),
        ('compose', ('up', '-d', '--pull', 'never')),
    ]


def test_worker_up_stops_on_a_conflicting_host_before_writing_or_starting_anything(monkeypatch, tmp_path):
    module, events = _worker_up_events(monkeypatch, tmp_path, fail_at=('check', 1))
    with pytest.raises(RuntimeError, match='check blocked'):
        module.main()
    assert events == [('pull', ('be:1', 'sb:1'), False), ('checks', False), ('sysbox', 'check')]


def test_worker_up_stops_before_writing_anything_when_a_preflight_check_fails(monkeypatch, tmp_path):
    failing = [__import__('worker_preflight').Check('docker', 'fail', 'daemon down')]
    module, events = _worker_up_events(monkeypatch, tmp_path, checks=failing)
    with pytest.raises(SystemExit) as stopped:
        module.main()
    assert stopped.value.code == 1
    assert events == [('pull', ('be:1', 'sb:1'), False), ('checks', False)]


def test_worker_up_does_not_start_the_other_services_when_enrollment_fails(monkeypatch, tmp_path):
    module, events = _worker_up_events(monkeypatch, tmp_path, fail_at=('enroll', 1))
    with pytest.raises(RuntimeError):
        module.main()
    assert ('compose', ('up', '-d', '--pull', 'never')) not in events


def test_create_e2e_service_writes_restricted_token_file(monkeypatch, tmp_path, capsys):
    spec = importlib.util.spec_from_file_location('sysfield_cli', ROOT / 'scripts/sysfield.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    captured = {}

    def fake_http_json(url, method, body, authenticated):
        captured.update(url=url, method=method, body=body, authenticated=authenticated)
        return {"token": "cf_" + "A" * 43}

    monkeypatch.setattr(module.lib, 'http_json', fake_http_json)
    output = tmp_path / 'e2e-token'
    monkeypatch.setattr(sys, 'argv', [
        'sysfield', 'auth', 'create-service', '--api-url', 'https://example.test',
        '--output', str(output),
    ])
    module.main()

    assert output.read_text() == 'cf_' + 'A' * 43 + '\n'
    assert output.stat().st_mode & 0o777 == 0o600
    assert captured['authenticated'] is True
    assert captured['body']['service'] == 'e2e-runner'
    assert captured['body']['scopes'] == ['e2e:run', 'scenario:publish']
    assert 'cf_' + 'A' * 43 not in capsys.readouterr().out


def test_create_service_refuses_overwrite(monkeypatch, tmp_path):
    spec = importlib.util.spec_from_file_location('sysfield_cli', ROOT / 'scripts/sysfield.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    output = tmp_path / 'e2e-token'
    output.write_text('existing\n')
    monkeypatch.setattr(module.lib, 'http_json', lambda *args, **kwargs: {"token": "cf_" + "A" * 43})
    monkeypatch.setattr(sys, 'argv', [
        'sysfield', 'auth', 'create-service', '--output', str(output),
    ])
    with pytest.raises(SystemExit):
        module.main()
    assert output.read_text() == 'existing\n'


def test_dry_run_does_not_publish(api):
    url, requests = api
    result = cli('scenario', 'import', '--all', '--dry-run', '--api-url', url)
    assert result.returncode == 0, result.stderr
    assert requests == []
    assert '[检查]' in result.stdout


def test_missing_directory_does_not_publish(tmp_path, api):
    url, requests = api
    result = cli('scenario', 'import', '--dir', str(tmp_path / 'missing'), '--api-url', url)
    assert result.returncode != 0
    assert '目录不存在' in result.stderr
    assert requests == []


def test_missing_template_is_validated_before_batch_publish(monkeypatch, tmp_path):
    import import_scenarios
    import argparse
    good = tmp_path / 'good'
    (good / 'sysbox').mkdir(parents=True)
    (good / 'sysbox' / 'main.hcl').write_text('topology {}')
    prod = tmp_path / 'prod'
    prod.mkdir()
    (prod / 'good').symlink_to(good)
    (prod / 'missing').symlink_to(tmp_path / 'absent')
    monkeypatch.setattr(lib, 'SCENARIOS_ROOT', tmp_path)
    monkeypatch.setattr(lib, 'scenario_dir', lambda name: prod / name)
    calls = []
    monkeypatch.setattr(lib, 'publish_scenario_files', lambda *args: calls.append(args))
    args = argparse.Namespace(dir=None, all=True, dry_run=False, api_url='http://unused')
    with pytest.raises(ValueError, match='目录不存在'):
        import_scenarios.run_import(args)
    assert calls == []


def test_cli_can_list_templates_from_other_directory(tmp_path):
    result = subprocess.run([sys.executable, str(ROOT / 'scripts/sysfield.py'), 'scenario', 'templates'], cwd=tmp_path, capture_output=True, text=True)
    assert result.returncode == 0, result.stderr
    assert 'L1-struts2' in result.stdout


def test_unreadable_directory_fails_bundle_validation(tmp_path, monkeypatch):
    (tmp_path / 'sysbox').mkdir()
    (tmp_path / 'sysbox' / 'main.hcl').write_text('topology {}')

    def walk(root, onerror=None):
        yield str(root / 'sysbox'), [], ['main.hcl']
        if onerror:
            onerror(PermissionError('unreadable assets'))

    monkeypatch.setattr(lib.os, 'walk', walk)
    with pytest.raises(PermissionError, match='unreadable assets'):
        lib.read_scenario_bundle(tmp_path)


def test_network_failure_reports_completed_imports(monkeypatch):
    import argparse
    import import_scenarios
    monkeypatch.setattr(lib, 'read_scenario_bundle', lambda path: {'sysbox/main.hcl': ''})
    calls = []

    def publish(*args):
        calls.append(args)
        if len(calls) == 2:
            raise TimeoutError('read timed out')
        return 'sha256:test'

    monkeypatch.setattr(lib, 'publish_scenario_files', publish)
    prod = lib.SCENARIOS_ROOT / 'prod'
    templates = sorted(p.name for p in prod.iterdir() if p.is_dir())
    args = argparse.Namespace(dir=None, all=True, dry_run=False, api_url='http://unused')
    with pytest.raises(SystemExit) as error:
        import_scenarios.run_import(args)
    assert f'{templates[1]}；已完成 1/{len(templates)}' in str(error.value)


def test_retired_templates_are_excluded_from_default_import(api):
    result = cli('scenario', 'templates')
    assert result.returncode == 0, result.stderr
    for name in ('L3-five-tier', 'L3-tree-alpha'):
        assert name not in result.stdout
    url, requests = api
    result = cli('scenario', 'import', '--all', '--api-url', url)
    assert result.returncode == 0, result.stderr
    assert len(requests) == len(sorted(p for p in (lib.SCENARIOS_ROOT / 'prod').iterdir() if p.is_dir()))
    for _, body in requests:
        topology = base64.b64decode(body['files']['sysbox/field.sysbox.hcl'])
        assert b'cvelab-runtime-' not in topology


@pytest.mark.parametrize('name', ['L3-five-tier', 'L3-tree-alpha',
    'test-L3-five-tier', 'test-L3-tree-alpha',
    'archive-test-L3-five-tier', 'archive-test-L3-tree-alpha'])
def test_retired_template_reports_archive_location_without_publication(name, api):
    url, requests = api
    result = cli('scenario', 'import', '--template', name, '--api-url', url)
    assert result.returncode != 0
    assert '已退役' in result.stderr
    assert 'campaigns/scenarios/archive/' in result.stderr
    assert requests == []


def test_explicit_archive_directory_import_warns_but_preserves_bundle(api):
    url, requests = api
    path = ROOT / 'campaigns/scenarios/archive/L3-five-tier'
    result = cli('scenario', 'import', '--dir', str(path), '--api-url', url)
    assert result.returncode == 0, result.stderr
    assert '已退役' in result.stdout
    assert len(requests) == 1
    assert requests[0][1]['files'] == lib.read_scenario_bundle(path)


def test_campaign_dispatch_passes_instance_paths_and_public_endpoint(monkeypatch,tmp_path):
    spec=importlib.util.spec_from_file_location('sysfield_cli',ROOT/'scripts/sysfield.py')
    module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module)
    env=tmp_path/'instance.env';env.write_text(f'SYSFIELD_DATA_DIR={tmp_path}/state\nSYSFIELD_AUTH_ORIGIN=https://review.example\n')
    calls=[]
    monkeypatch.setattr(module.subprocess,'run',lambda argv,**kw:calls.append((argv,kw)))
    monkeypatch.setattr(sys,'argv',['sysfield','campaign','status','-f','campaigns/campaign.example.yaml','--project','review','--env-file',str(env)])
    module.main()
    argv,options=calls[0]
    assert argv[-2:]==['--api-url','https://review.example']
    assert options['env']['SYSFIELD_DATA_DIR']==str(tmp_path/'state')
    assert options['env']['SYSFIELD_COMPOSE_PROJECT']=='review'


def test_compose_passes_everything_after_the_separator_to_compose_py(monkeypatch):
    module = _load_cli()
    seen = []
    monkeypatch.setattr(module, '_run', lambda command: seen.append(command))
    monkeypatch.setattr(sys, 'argv', ['sysfield', 'compose', '--env-file', 'worker.env', '--', 'up', '-d'])
    module.main()
    assert seen[0][1].endswith('scripts/compose.py') and seen[0][2:] == ['--env-file', 'worker.env', '--', 'up', '-d']


def test_scenario_images_passes_its_arguments_through(monkeypatch):
    module = _load_cli()
    seen = []
    monkeypatch.setattr(module, '_run', lambda command: seen.append(command))
    monkeypatch.setattr(sys, 'argv', ['sysfield', 'scenario', 'images', '--help'])
    module.main()
    assert seen[0][1].endswith('scripts/scenario_images.py') and seen[0][2:] == ['--help']


def test_up_offline_asks_make_for_the_offline_start(monkeypatch):
    module = _load_cli()
    calls = []
    monkeypatch.setattr(module, '_run', lambda command: calls.append(command))
    monkeypatch.setattr(sys, 'argv', ['sysfield', 'up', '--offline', '--service', 'api'])
    module.main()
    assert calls == [['make', '--no-print-directory', '-C', str(ROOT), 'up', 'SERVICE=api', 'OFFLINE=1']]
    calls.clear()
    monkeypatch.setattr(sys, 'argv', ['sysfield', 'up'])
    module.main()
    assert calls == [['make', '--no-print-directory', '-C', str(ROOT), 'up']], 'online stays exactly as it was'


def test_offline_is_only_an_option_of_up(monkeypatch):
    module = _load_cli()
    monkeypatch.setattr(module, '_run', lambda command: None)
    for command in ('deploy', 'down', 'status', 'health'):
        monkeypatch.setattr(sys, 'argv', ['sysfield', command, '--offline'])
        with pytest.raises(SystemExit):
            module.main()


def test_make_up_without_offline_builds_and_with_offline_never_builds_or_pulls():
    import re
    text = (ROOT / 'Makefile').read_text(encoding='utf-8')
    recipe = re.search(r'^up:.*\n((?:\t.*\n)+)', text, re.M).group(1)
    assert '--build' in recipe and 'OFFLINE' in recipe
    offline = [line for line in recipe.splitlines() if '--no-build' in line]
    assert offline and all('--pull never' in line for line in offline), recipe


def test_a_failed_container_command_shows_what_it_printed(monkeypatch, tmp_path, capsys):
    """`worker add` with an administrator that is not approved used to exit 1 with no message at all: the registry
    command runs in a container whose output is captured, and the handler kept only the exit status."""
    module, _ = _worker_up_events(monkeypatch, tmp_path)

    def refused(args, action):
        raise subprocess.CalledProcessError(1, ["docker", "compose", "run"], output="", stderr="--admin must name an approved administrator: permission denied\n")
    monkeypatch.setattr(module, "_run_sysbox_step", refused)
    with pytest.raises(SystemExit) as stopped:
        module.main()
    assert stopped.value.code == 1
    assert "approved administrator" in capsys.readouterr().err
