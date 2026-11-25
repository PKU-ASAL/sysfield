from pathlib import Path
import importlib
import sys

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'scripts'))


def module():
    assert (ROOT / 'scripts/instance.py').is_file(), 'shared instance resolver is missing'
    return importlib.import_module('instance')


def resolve(tmp_path, content='', **kw):
    env = tmp_path / 'instance.env'
    env.write_text(content)
    return module().resolve_instance(project=kw.pop('project', 'review'), env_file=env, caller_cwd=tmp_path, environ=kw.pop('environ', {}), profiles=kw.pop('profiles', None), **kw)


def test_default_paths_are_absolute_and_project_owned(tmp_path):
    ctx = resolve(tmp_path)
    assert ctx.data_root == ROOT / '.sysfield/review'
    assert ctx.env_file.is_absolute()
    assert ctx.backup_root != ctx.data_root


def test_explicit_empty_profiles_are_preserved(tmp_path):
    assert resolve(tmp_path, profiles=()).profiles == ()


def test_env_paths_resolve_from_env_file_not_cwd(tmp_path):
    ctx = resolve(tmp_path, 'SYSFIELD_DATA_DIR="./state with spaces"\n')
    assert ctx.data_root == tmp_path / 'state with spaces'


def test_legacy_path_requires_explicit_absolute_configuration(tmp_path):
    with pytest.raises(ValueError, match='absolute'):
        resolve(tmp_path, 'SYSFIELD_DATA_DIR=../.sysfield\n')


def test_project_conflict_is_rejected(tmp_path):
    with pytest.raises(ValueError, match='project'):
        resolve(tmp_path, environ={'COMPOSE_PROJECT_NAME': 'other'})


def test_unknown_profile_is_rejected(tmp_path):
    with pytest.raises(ValueError, match='profile'):
        resolve(tmp_path, profiles=('typo',))


def test_old_sysbox_home_is_never_silently_repointed(tmp_path):
    with pytest.raises(ValueError, match='SYSBOX_HOST_HOME_DIR'):
        resolve(tmp_path, 'SYSBOX_HOST_HOME_DIR=./old-home\n')


def test_context_does_not_create_directories(tmp_path):
    ctx = resolve(tmp_path, 'SYSFIELD_DATA_DIR=./missing\n')
    assert not ctx.data_root.exists()


def test_compose_argv_pins_project_env_files_and_profiles(tmp_path):
    ctx = resolve(tmp_path, profiles=('access',))
    assert (ROOT / 'scripts/compose.py').exists()
    compose = importlib.import_module('compose')
    files = (ROOT / 'deploy/compose.yaml', ROOT / 'tests/e2e/compose.override.yaml')
    argv = compose.compose_argv(ctx, compose_files=files, args=('config', '--quiet'))
    assert argv == ['docker', 'compose', '--project-name', 'review', '--env-file', str(ctx.env_file), '--profile', 'access', '-f', str(files[0]), '-f', str(files[1]), 'config', '--quiet']


def test_paths_cannot_overlap_backups(tmp_path):
    with pytest.raises(ValueError, match='backup'):
        resolve(tmp_path, 'SYSFIELD_DATA_DIR=./state\nBACKUP_DIR=./state/backups\n')


def test_ambient_compose_profiles_cannot_enable_an_unselected_layer(tmp_path):
    ctx = resolve(tmp_path, profiles=())
    assert ctx.environment({'COMPOSE_PROFILES': 'access'})['COMPOSE_PROFILES'] == ''


def test_config_environment_profiles_match_context(tmp_path):
    ctx = resolve(tmp_path, profiles=('observe',))
    assert ctx.environment({})['COMPOSE_PROFILES'] == 'observe'


def test_unquoted_hash_is_not_a_comment(tmp_path):
    assert resolve(tmp_path, 'SYSFIELD_DATA_DIR=./state#one\n').data_root==tmp_path/'state#one'


def test_blank_port_matches_compose_default(tmp_path):
    assert resolve(tmp_path, 'SYSFIELD_API_HOST_PORT=\n').api_url=='http://127.0.0.1:39880'


def test_ipv6_host_is_bracketed(tmp_path):
    assert resolve(tmp_path, 'SYSFIELD_API_HOST_ADDR=::1\n').api_url=='http://[::1]:39880'


def test_default_path_symlink_cannot_point_inside_deploy(tmp_path,monkeypatch):
    root=tmp_path/'repo';(root/'deploy').mkdir(parents=True)
    (root/'.sysfield').symlink_to(root/'deploy',target_is_directory=True)
    monkeypatch.setattr(module(),'ROOT',root)
    with pytest.raises(ValueError,match='outside deploy'):
        resolve(tmp_path)


def test_observation_expectation_comes_from_selected_profiles(tmp_path):
    import instance
    config=tmp_path/'instance.env';config.write_text('')
    for profiles,value in [(('observe',),'true'),((),'false')]:
        ctx=instance.resolve_instance(project='test',env_file=config,caller_cwd=tmp_path,environ={},profiles=profiles)
        assert ctx.environment({'SYSFIELD_OBSERVATION_EXPECTED':'wrong'})['SYSFIELD_OBSERVATION_EXPECTED']==value


def test_the_registry_mode_written_by_init_is_visible_to_the_worker_commands(tmp_path):
    """`sysfield init --mode control` writes SYSFIELD_WORKER_REGISTRY=database. `worker add` must see it: found on the
    first real deployment, where it fell into the legacy file path and tried to open `-` as a join file."""
    import worker_cli
    ctx = resolve(tmp_path, 'SYSFIELD_WORKER_REGISTRY=database\n')
    assert ctx.settings.get('SYSFIELD_WORKER_REGISTRY') == 'database'
    assert worker_cli.database_mode(ctx)
    assert not worker_cli.database_mode(resolve(tmp_path, '# SYSFIELD_WORKER_REGISTRY=database\n'))
