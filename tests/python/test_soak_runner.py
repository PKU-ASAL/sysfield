from pathlib import Path
import importlib.util
import pytest

ROOT=Path(__file__).resolve().parents[2]
spec=importlib.util.spec_from_file_location('isolated_soak',ROOT/'scripts/soak/isolated_runner.py')
runner=importlib.util.module_from_spec(spec)
spec.loader.exec_module(runner)


def test_runner_never_mounts_host_execution_resources(tmp_path):
    args=runner.runner_args('cf-soak-0123456789', ROOT, tmp_path, 'soak:test')
    assert '--privileged' in args
    assert '--network=host' not in args and '--pid=host' not in args
    mounts = [args[i+1] for i,value in enumerate(args) if value=='--mount']
    assert all('/var/run/docker.sock' not in mount and '/run/netns' not in mount for mount in mounts)
    assert '--host=unix:///var/run/docker.sock' in args
    assert not any('tcp://' in arg for arg in args)
    assert '--cpus=4' in args and '--memory=12g' in args and '--memory-swap=12g' in args


def test_isolation_proof_rejects_shared_daemon_or_namespace():
    with pytest.raises(ValueError):runner.validate_isolation('same','same','net:[1]','net:[2]')
    with pytest.raises(ValueError):runner.validate_isolation('outer','inner','net:[1]','net:[1]')
    runner.validate_isolation('outer','inner','net:[1]','net:[2]')


def test_unverified_cleanup_cannot_remove_runner():
    assert not runner.may_remove({'success':False,'cleanup_verified':True})
    assert not runner.may_remove({'success':True,'cleanup_verified':False})
    assert runner.may_remove({'success':True,'cleanup_verified':True})
