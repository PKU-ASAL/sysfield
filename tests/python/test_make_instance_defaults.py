import os
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def dry(tmp_path, content, *args):
    config = tmp_path / 'instance.env'
    config.write_text(content)
    env = {k: v for k, v in os.environ.items() if k not in ('PROJECT', 'PROFILES', 'COMPOSE_PROJECT_NAME', 'CYBERFIELD_COMPOSE_PROJECT')}
    return subprocess.run(['make', '-n', 'status', f'ENV_FILE={config}', *args], cwd=ROOT, env=env, text=True, capture_output=True)


def test_make_reads_instance_and_profiles(tmp_path):
    result = dry(tmp_path, 'COMPOSE_PROJECT_NAME=sysfield-custom\nPROFILES=access\n')
    assert result.returncode == 0, result.stderr
    assert '--project "sysfield-custom"' in result.stdout
    assert '--profiles access --' in result.stdout


def test_make_preserves_explicit_empty_profiles(tmp_path):
    result = dry(tmp_path, 'COMPOSE_PROJECT_NAME=sysfield-custom\nPROFILES=access observe\n', 'PROFILES=')
    assert result.returncode == 0, result.stderr
    assert '--profiles  --' in result.stdout


def test_make_rejects_invalid_profile(tmp_path):
    result = dry(tmp_path, 'COMPOSE_PROJECT_NAME=sysfield-custom\nPROFILES=wrong\n')
    assert result.returncode != 0


def test_missing_env_does_not_break_build_planning(tmp_path):
    result = subprocess.run(['make', '-n', 'build-api', f'ENV_FILE={tmp_path / "missing.env"}'], cwd=ROOT, text=True, capture_output=True)
    assert result.returncode == 0, result.stderr


def test_env_values_are_not_executed(tmp_path):
    marker = tmp_path / 'unexpected'
    result = dry(tmp_path, f'COMPOSE_PROJECT_NAME=$(touch {marker})\n')
    assert result.returncode != 0
    assert not marker.exists()


def test_default_profiles_include_observation(tmp_path):
    result = dry(tmp_path, 'COMPOSE_PROJECT_NAME=sysfield-custom\n')
    assert result.returncode == 0, result.stderr
    assert '--profiles access observe --' in result.stdout


def test_disposable_db_project_does_not_require_deployment_env(tmp_path):
    # Replace the recipe: verify expansion without ever starting Docker.
    probe = tmp_path / 'probe.mk'
    probe.write_text(f'include {ROOT / "Makefile"}\n'
                     'test-db:\n\t@printf "%s\\n" "$(TEST_PROJECT_PREFIX)"\n')
    result = subprocess.run(['make', '-f', str(probe), 'test-db',
                             f'ENV_FILE={tmp_path / "missing.env"}'],
                            cwd=ROOT, text=True, capture_output=True)
    assert result.returncode == 0, result.stderr
    assert result.stdout.strip() == 'sysfield-test'
    recipe = (ROOT / 'Makefile').read_text().split('test-db:')[1].split('test-module:')[0]
    assert '$(PROJECT)' not in recipe
