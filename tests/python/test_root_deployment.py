from pathlib import Path
import subprocess
import sys
import yaml

ROOT = Path(__file__).resolve().parents[2]


def test_single_web_image_and_root_routes():
    assert not (ROOT / 'deploy/match.compose.yaml').exists()
    assert not (ROOT / 'deploy/images/apps.Dockerfile').exists()
    config = (ROOT / 'deploy/nginx.conf').read_text()
    assert '/match' not in config
    assert 'location = /auth/continue' in config
    assert 'try_files $uri /index.html;' in config
    image = (ROOT / 'deploy/images/web.Dockerfile').read_text()
    assert 'dist /usr/share/nginx/html\n' in image


def test_compose_has_one_public_origin_and_private_web_binding():
    services = yaml.safe_load((ROOT / 'deploy/compose.yaml').read_text())['services']
    for name in ('api', 'gateway'):
        assert services[name]['environment']['SYSFIELD_AUTH_ORIGIN'] == '${SYSFIELD_AUTH_ORIGIN:?set the public browser origin}'
        assert 'SYSFIELD_PUBLIC_URL' not in services[name]['environment']
    assert services['grafana']['environment']['GF_SERVER_ROOT_URL'] == '${SYSFIELD_AUTH_ORIGIN:?set the public browser origin}/grafana/'
    assert services['web']['ports'] == ['${SYSFIELD_WEB_HOST_ADDR:-127.0.0.1}:${SYSFIELD_WEB_PORT:-39888}:8080']


def test_health_uses_auth_origin(tmp_path):
    env = tmp_path / 'instance.env'
    env.write_text(f'COMPOSE_PROJECT_NAME=root-test\nSYSFIELD_DATA_DIR={tmp_path}/state\nSYSFIELD_AUTH_ORIGIN=https://field.example\n')
    result = subprocess.run([sys.executable, 'scripts/instance_setting.py', '--env-file', str(env), 'web_url'], cwd=ROOT, capture_output=True, text=True, check=True)
    assert result.stdout.strip() == 'https://field.example'
