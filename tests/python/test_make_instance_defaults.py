import os
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def make_env(*drop):
    """Environment for a make subprocess.

    A non-zero MAKELEVEL (or MAKEFLAGS/MFLAGS) makes the child a sub-make,
    which turns on --print-directory and adds "Entering/Leaving directory"
    lines to its stdout. These tests assert on that stdout, so those variables
    must not leak in from the make run that started pytest.
    """
    excluded = {'MAKEFLAGS', 'MFLAGS', 'MAKELEVEL', 'MAKE', *drop}
    return {k: v for k, v in os.environ.items() if k not in excluded}


def dry(tmp_path, content, *args):
    config = tmp_path / 'instance.env'
    config.write_text(content)
    env = make_env('PROJECT', 'PROFILES', 'COMPOSE_PROJECT_NAME', 'SYSFIELD_COMPOSE_PROJECT')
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
                            cwd=ROOT, env=make_env(), text=True, capture_output=True)
    assert result.returncode == 0, result.stderr
    assert result.stdout.strip() == 'sysfield-test'
    recipe = (ROOT / 'Makefile').read_text().split('test-db:')[1].split('test-module:')[0]
    assert '$(PROJECT)' not in recipe


def test_build_defaults_to_images_without_starting_services(tmp_path):
    config = tmp_path / 'instance.env'
    config.write_text('COMPOSE_PROJECT_NAME=sysfield-build\nPROFILES=access observe\n')
    result = subprocess.run(['make', '-n', 'build', f'ENV_FILE={config}'],
                            cwd=ROOT, env=make_env(), text=True, capture_output=True)
    assert result.returncode == 0, result.stderr
    assert '--profiles access observe -- build' in result.stdout
    assert 'go build' not in result.stdout
    assert ' up ' not in result.stdout
    assert 'pnpm' not in result.stdout


def test_build_service_selects_only_requested_image(tmp_path):
    config = tmp_path / 'instance.env'
    config.write_text('COMPOSE_PROJECT_NAME=sysfield-build\nPROFILES=\n')
    result = subprocess.run(['make', '-n', 'build', 'SERVICE=web', f'ENV_FILE={config}'],
                            cwd=ROOT, text=True, capture_output=True)
    assert result.returncode == 0, result.stderr
    assert '-- build web' in result.stdout


def test_build_binary_emits_commands_without_instance_config(tmp_path):
    result = subprocess.run(['make', '-n', 'build-binary', f'ENV_FILE={tmp_path / "missing.env"}'],
                            cwd=ROOT, text=True, capture_output=True)
    assert result.returncode == 0, result.stderr
    assert 'go build -trimpath -o' in result.stdout
    assert './cmd/...' in result.stdout
    assert 'compose.py' not in result.stdout
