import sys
from pathlib import Path
import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'scripts'))
from migrate_config import convert
from instance import resolve_instance


def test_conversion_preserves_values_and_pins_old_identity(tmp_path):
    source = tmp_path / 'old.env'
    target = tmp_path / 'new.env'
    source.write_text('COMPOSE_PROJECT_NAME=legacy-instance\nCYBERFIELD_DATA_DIR=/srv/legacy-data\nCYBERFIELD_MASTER_KEY=private-example\nPROFILES=access\n')
    original = source.read_bytes()
    convert(source, target)
    assert source.read_bytes() == original
    assert target.stat().st_mode & 0o777 == 0o600
    text = target.read_text()
    assert 'SYSFIELD_MASTER_KEY=private-example' in text
    assert 'SYSFIELD_POSTGRES_VOLUME=legacy-instance_cyberfield-pg' in text
    assert 'SYSFIELD_POSTGRES_DB=cyberfield' in text
    ctx = resolve_instance(project=None, env_file=target, caller_cwd=tmp_path, environ={})
    assert ctx.project == 'legacy-instance'
    assert ctx.data_root == Path('/srv/legacy-data')
    with pytest.raises(FileExistsError): convert(source, target)


def test_mixed_keys_and_implicit_data_root_are_rejected(tmp_path):
    for text in ['CYBERFIELD_MASTER_KEY=old\nSYSFIELD_MASTER_KEY=new\n', 'COMPOSE_PROJECT_NAME=legacy\n']:
        source = tmp_path / 'old.env'
        source.write_text(text)
        with pytest.raises(ValueError): convert(source, tmp_path / 'out.env')
        assert not (tmp_path / 'out.env').exists()


def test_ordinary_launch_rejects_unconverted_configuration(tmp_path):
    source = tmp_path / 'old.env'
    source.write_text('CYBERFIELD_DATA_DIR=/srv/old\n')
    with pytest.raises(ValueError, match='legacy setting'):
        resolve_instance(project=None, env_file=source, caller_cwd=tmp_path, environ={})


def test_project_alias_is_preserved_and_conflicts_rejected(tmp_path):
    source = tmp_path / 'source.env'
    target = tmp_path / 'target.env'
    source.write_text('PROJECT=existing\nCYBERFIELD_DATA_DIR=/srv/existing\n')
    convert(source, target)
    assert 'COMPOSE_PROJECT_NAME=existing' in target.read_text()
    assert 'SYSFIELD_POSTGRES_VOLUME=existing_cyberfield-pg' in target.read_text()
    target.unlink()
    source.write_text('PROJECT=existing\nCOMPOSE_PROJECT_NAME=different\nCYBERFIELD_DATA_DIR=/srv/existing\n')
    with pytest.raises(ValueError, match='conflict'): convert(source, target)
    assert not target.exists()


def test_gateway_exception_and_collision(tmp_path):
    source = tmp_path / 'source.env'
    target = tmp_path / 'target.env'
    source.write_text('CYBERFIELD_DATA_DIR=/srv/existing\nCYBERFIELD_GATEWAY_CYBERFIELD_URL=https://private.example\n')
    convert(source, target)
    assert 'SYSFIELD_GATEWAY_SYSFIELD_URL=https://private.example' in target.read_text()
    target.unlink()
    source.write_text(source.read_text()+'SYSFIELD_GATEWAY_SYSFIELD_URL=https://other.example\n')
    with pytest.raises(ValueError, match='mixed'): convert(source, target)
    assert not target.exists()


def test_interpolation_requires_explicit_review_without_output(tmp_path):
    source = tmp_path / 'source.env'
    source.write_text('CYBERFIELD_DATA_DIR=/srv/existing\nCYBERFIELD_MASTER_KEY=${CYBERFIELD_OLD_SECRET}\n')
    target = tmp_path / 'target.env'
    with pytest.raises(ValueError, match='interpolation'): convert(source, target)
    assert not target.exists()


def test_compose_preserves_explicit_old_volume_names_after_conversion(tmp_path):
    import os
    import subprocess
    import json
    import shutil
    if not shutil.which('docker'): pytest.skip('Docker Compose is required for config validation')
    source = tmp_path / 'old.env'
    output = tmp_path / 'new.env'
    source.write_text('COMPOSE_PROJECT_NAME=legacy-fixture\nCYBERFIELD_DATA_DIR=/tmp/legacy-fixture-state\nCYBERFIELD_MASTER_KEY=synthetic-master-key-01234567890123456789\nCYBERFIELD_WG_PRIVATE_KEY=' + 'a' * 64 + '\nCYBERFIELD_WG_CONTROL_TOKEN=synthetic-control-token-01234567890123456789\nGRAFANA_ADMIN_PASSWORD=synthetic-password\nSYSFIELD_AUTH_ORIGIN=http://127.0.0.1:39888\n')
    convert(source, output)
    env = {key: value for key, value in os.environ.items() if not key.startswith(('CYBERFIELD_', 'SYSFIELD_', 'COMPOSE_'))}
    result = subprocess.run(['docker', 'compose', '--env-file', str(output), '-f', str(ROOT / 'deploy/compose.yaml'), 'config', '--format', 'json'], env=env, capture_output=True, text=True, check=True)
    config = json.loads(result.stdout)
    assert config['volumes']['sysfield-pg']['name'] == 'legacy-fixture_cyberfield-pg'
    assert config['volumes']['sysfield-service-tokens']['name'] == 'legacy-fixture_cyberfield-service-tokens'
    assert config['services']['postgres']['environment']['POSTGRES_DB'] == 'cyberfield'
    assert 'postgres://cyberfield:cyberfield@postgres:5432/cyberfield?' in config['services']['api']['environment']['SYSFIELD_DATABASE_URL']
