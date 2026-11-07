"""Application selection must not couple public sites to a competition instance."""
import importlib.util
import sys
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'scripts'))


def app_module():
    path = ROOT / 'scripts/app_services.py'
    assert path.exists(), 'independent application entry point is missing'
    spec = importlib.util.spec_from_file_location('app_services', path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def test_selection_is_explicit_validated_and_deduplicated():
    import pytest
    app = app_module()
    assert app.select_apps('website benchmark website') == ('website', 'benchmark')
    for value in ('', 'web', 'website unknown', 'website;false'):
        with pytest.raises(ValueError):
            app.select_apps(value)


def test_static_plan_does_not_read_match_environment(tmp_path):
    app = app_module()
    plans = app.deployment_plan('deploy', ('website', 'benchmark'),
                                env_file=tmp_path / 'absent.env', public_env=None,
                                public_project='sysfield-public-test')
    assert len(plans) == 1
    command, environment = plans[0]
    assert 'deploy/public.compose.yaml' in ' '.join(command)
    assert 'deploy/compose.yaml' not in ' '.join(command)
    assert command[-2:] == ['website', 'benchmark']
    assert '--wait' in command and '--build' in command
    assert '--env-file' in command and command[command.index('--env-file') + 1] == '/dev/null'
    assert environment.get('COMPOSE_PROFILES', '') == ''


def test_match_uses_existing_instance_and_web_identity(tmp_path):
    app = app_module()
    env = tmp_path / 'match.env'
    env.write_text(f'COMPOSE_PROJECT_NAME=match-test\nSYSFIELD_DATA_DIR={tmp_path}/state\nPROFILES=\n')
    plans = app.deployment_plan('status', ('match',), env_file=env,
                                public_env=None, public_project='public-test')
    command, environment = plans[0]
    assert command[command.index('--project-name') + 1] == 'match-test'
    assert any(p.endswith('match.compose.yaml') for p in command)
    assert command[-3:] == ['ps', '-a', 'web']
    assert environment['COMPOSE_PROJECT_NAME'] == 'match-test'


def test_stop_never_removes_dependencies_or_data(tmp_path):
    app = app_module()
    command, _ = app.deployment_plan('stop', ('website',),
                                    env_file=tmp_path / 'absent', public_env=None,
                                    public_project='public-test')[0]
    assert command[-2:] == ['stop', 'website']
    assert not {'down', '--volumes', '--remove-orphans'} & set(command)


def test_make_exposes_dev_without_instance_config():
    result = subprocess.run(['make', '-n', 'dev', 'APPS=website benchmark',
                             'ENV_FILE=/nonexistent'], cwd=ROOT, capture_output=True, text=True)
    assert result.returncode == 0, result.stderr
    assert 'app_services.py' in result.stdout


def test_static_compose_has_only_independent_static_services():
    import yaml
    data = yaml.safe_load((ROOT / 'deploy/public.compose.yaml').read_text())
    assert set(data['services']) == {'website', 'benchmark'}
    for name, service in data['services'].items():
        assert not service.get('depends_on')
        assert service['build']['target'] == name
        assert service['healthcheck']['test'][-1].endswith('/healthz')


def test_match_only_config_retains_canonical_proxy_contract():
    result = subprocess.run(['node', 'deploy/render-match-nginx.mjs'], cwd=ROOT,
                            capture_output=True, text=True, check=True)
    source = (ROOT / 'deploy/nginx.conf').read_text()
    marker = '    # sysfield 纯 JSON API'
    assert result.stdout.split(marker)[1] == source.split(marker)[1]
    assert 'location = / { return 302 /match/' in result.stdout
    assert '/benchmark/' not in result.stdout


def test_make_rejects_unknown_app_before_external_commands():
    result = subprocess.run(['make', 'deploy-apps', 'APPS=unknown', 'ENV_FILE=/nonexistent'],
                            cwd=ROOT, capture_output=True, text=True)
    assert result.returncode != 0
    assert 'APPS must select' in result.stderr


def test_group_cleans_up_other_processes_after_failure(tmp_path):
    import time
    app = app_module()
    marker = tmp_path / 'survived'
    slow = [sys.executable, '-c', f'import time; from pathlib import Path; time.sleep(1); Path({str(marker)!r}).touch()']
    failed = [sys.executable, '-c', 'raise SystemExit(7)']
    assert app.run_group([(slow, None, ROOT), (failed, None, ROOT)]) == 7
    time.sleep(1.1)
    assert not marker.exists()


def test_development_website_keeps_embedded_benchmark_when_not_selected():
    app = app_module()
    env = app.development_environment(('website',), '127.0.0.1', app.PORTS, {})
    assert env['PUBLIC_BENCHMARK_ORIGIN'] == env['PUBLIC_WEBSITE_ORIGIN']
    env = app.development_environment(('website', 'benchmark'), '127.0.0.1', app.PORTS, {})
    assert env['PUBLIC_BENCHMARK_ORIGIN'] == 'http://127.0.0.1:4322'
    env = app.development_environment(('website',), '127.0.0.1', app.PORTS,
                                      {'PUBLIC_BENCHMARK_ORIGIN': 'https://bench.example.com'})
    assert env['PUBLIC_BENCHMARK_ORIGIN'] == 'https://bench.example.com'


def test_path_ingress_preserves_root_campaign_invitation():
    source = (ROOT / 'deploy/nginx/ingress-paths.conf.example').read_text()
    assert 'if ($arg_campaign != "") { return 302 /match/$is_args$args; }' in source
