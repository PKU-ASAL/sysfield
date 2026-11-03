from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[2]


def test_go_build_only_copies_source_inputs():
    candidates = [ROOT / 'deploy/images/cyberfield.Dockerfile', ROOT / 'deploy/images/cyberfield.Dockerfile']
    text = next(p for p in candidates if p.exists()).read_text()
    assert 'COPY . .' not in text, 'whole context includes local credentials'
    for folder in ('cmd', 'internal', 'migrations'):
        assert f'COPY services/match/{folder}/' in text


def test_runtime_paths_are_explicit_and_outside_deploy():
    data = yaml.safe_load((ROOT / 'deploy/compose.yaml').read_text())
    for name in ('sysbox-api', 'sysbox-agent'):
        mounts = data['services'][name]['volumes']
        assert not any('./sysbox/.sysbox' in v for v in mounts)
        assert any('CYBERFIELD_DATA_DIR' in v and '/var/lib/sysbox' in v for v in mounts)


def test_socket_access_is_declared_as_host_capability():
    data = yaml.safe_load((ROOT / 'deploy/compose.yaml').read_text())
    assert 'sysbox-api' in data.get('x-cyberfield-host-access', {}).get('docker-socket', [])


def test_web_healthchecks_control_plane_readiness():
    data=yaml.safe_load((ROOT/'deploy/compose.yaml').read_text())
    assert data['services']['web']['healthcheck']['test'][-1].endswith('/ready')


def test_dsh_image_pins_a_coherent_release_and_checks_headless_plugin():
    text=(ROOT/'deploy/dsh/Dockerfile').read_text()
    assert '@deepseek-ai/dsh@0.1.5-rc.3' in text
    assert 'dsh-sandbox-local' in text
    assert 'requireFromDsh.resolve' in text
