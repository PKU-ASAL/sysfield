from __future__ import annotations

import subprocess
import json
import urllib.error
from pathlib import Path

import pytest

from tests.e2e.harness import stack as stack_module
from tests.e2e.harness.stack import Stack


def test_stack_allocates_unique_projects_and_ports(tmp_path: Path) -> None:
    first = Stack.create(tmp_path / "one")
    second = Stack.create(tmp_path / "two")
    assert first.project != second.project
    assert set(first.ports.values()).isdisjoint(second.ports.values())
    assert all(port > 0 for port in first.ports.values())


def test_stack_environment_uses_test_owned_paths(tmp_path: Path) -> None:
    stack = Stack.create(tmp_path / "run")
    environment = stack.environment()
    assert environment["COMPOSE_PROJECT_NAME"] == stack.project
    assert environment["E2E_ARTIFACT_DIR"] == str((tmp_path / "run").resolve())
    assert environment["SYSFIELD_MASTER_KEY"]
    assert len(environment["SYSFIELD_WG_CONTROL_TOKEN"]) >= 32
    assert environment["SYSFIELD_WG_CONTROL_TOKEN"] != environment["SYSFIELD_MASTER_KEY"]
    assert stack.environment()["SYSFIELD_WG_CONTROL_TOKEN"] == environment["SYSFIELD_WG_CONTROL_TOKEN"]
    assert environment["OAUTH_SUPER_ADMIN_STUDENT_ID"] == "e2e-admin"


def test_wireguard_preflight_rejects_unprivileged_runner(monkeypatch) -> None:
    monkeypatch.setattr(stack_module.os, "geteuid", lambda: 1000)
    monkeypatch.setattr(stack_module.shutil, "which", lambda _: "/usr/bin/wg-quick")
    monkeypatch.setattr(stack_module.Path, "exists", lambda self: True)
    with pytest.raises(RuntimeError, match="root|CAP_NET_ADMIN"):
        stack_module.check_wireguard_prerequisites()


def test_preflight_requires_ip_binary(monkeypatch) -> None:
    monkeypatch.setattr(
        stack_module.shutil, "which", lambda name: None if name == "ip" else f"/usr/bin/{name}"
    )
    monkeypatch.setattr(stack_module.os, "geteuid", lambda: 0)
    monkeypatch.setattr(stack_module.Path, "exists", lambda self: True)
    with pytest.raises(RuntimeError, match="requires ip on the host"):
        stack_module.check_wireguard_prerequisites()


def test_preflight_requires_netns_capability(monkeypatch) -> None:
    monkeypatch.setattr(stack_module.shutil, "which", lambda _: "/usr/bin/x")
    monkeypatch.setattr(stack_module.os, "geteuid", lambda: 0)
    monkeypatch.setattr(stack_module.Path, "exists", lambda self: True)

    def fake_run(cmd, **kwargs):
        if cmd[:3] == ["ip", "netns", "add"]:
            return subprocess.CompletedProcess(cmd, 1, "", "permission denied")
        return subprocess.CompletedProcess(cmd, 0, "", "")

    monkeypatch.setattr(stack_module.subprocess, "run", fake_run)
    with pytest.raises(RuntimeError, match="netns|CAP_NET_ADMIN"):
        stack_module.check_wireguard_prerequisites()


def test_ensure_dsh_network_creates_when_missing(monkeypatch, tmp_path: Path) -> None:
    calls: list[list[str]] = []

    def fake_run(cmd, **kwargs):
        calls.append(list(cmd))
        if cmd[:3] == ["docker", "network", "inspect"]:
            return subprocess.CompletedProcess(cmd, 1, "", "No such network")
        return subprocess.CompletedProcess(cmd, 0, "", "")

    monkeypatch.setattr(stack_module.subprocess, "run", fake_run)
    stack = Stack.create(tmp_path / "run")
    stack._ensure_dsh_network()
    assert ["docker", "network", "inspect", stack_module.DSH_NETWORK] in calls
    assert ["docker", "network", "create", "--subnet", stack_module.DSH_SUBNET, "--label", "sysfield.e2e.project=" + stack.project, stack_module.DSH_NETWORK] in calls


def test_ensure_dsh_network_reuses_only_owned_network(monkeypatch, tmp_path: Path) -> None:
    stack=Stack.create(tmp_path / 'run')
    calls=[]
    network={'Labels':{'sysfield.e2e.project':stack.project},'IPAM':{'Config':[{'Subnet':stack_module.DSH_SUBNET}]}}
    def fake_run(cmd, **kwargs):
        calls.append(cmd)
        return subprocess.CompletedProcess(cmd,0,json.dumps([network]),'')
    monkeypatch.setattr(stack_module.subprocess,'run',fake_run)
    stack._ensure_dsh_network()
    assert stack.owns_dsh_network
    assert not any(c[:3]==['docker','network','create'] for c in calls)
    stack._remove_dsh_network()
    assert ['docker','network','rm',stack_module.DSH_NETWORK] in calls


def test_restart_data_plane_restarts_only_the_data_plane(monkeypatch, tmp_path: Path) -> None:
    stack = Stack.create(tmp_path / "run")
    calls: list[list[str]] = []
    waited: list[str] = []

    def fake_compose(self, *args):
        calls.append(list(args))
        return subprocess.CompletedProcess(args, 0, "", "")

    monkeypatch.setattr(Stack, "_compose", fake_compose)
    monkeypatch.setattr(Stack, "_wait_for_data_plane", lambda self, **kwargs: waited.append("waited"))

    stack.restart_data_plane()

    assert calls == [["restart", "access"]], "only the data plane may be restarted"
    assert waited == ["waited"], "recovery must not be measured before the data plane answers again"


def test_wait_for_data_plane_polls_until_healthy(monkeypatch, tmp_path: Path) -> None:
    stack = Stack.create(tmp_path / "run")
    attempts = {"count": 0}

    class FakeResponse:
        status = 200

        def __enter__(self):
            return self

        def __exit__(self, *exc):
            return False

    def fake_urlopen(url, timeout=None):
        attempts["count"] += 1
        if attempts["count"] < 3:
            raise urllib.error.URLError("connection refused")
        assert url.endswith("/health")
        return FakeResponse()

    monkeypatch.setattr(stack_module.urllib.request, "urlopen", fake_urlopen)
    monkeypatch.setattr(stack_module.time, "sleep", lambda _: None)

    stack._wait_for_data_plane()
    assert attempts["count"] == 3


def test_wait_for_data_plane_gives_up_instead_of_hanging(monkeypatch, tmp_path: Path) -> None:
    stack = Stack.create(tmp_path / "run")

    def fake_urlopen(url, timeout=None):
        raise urllib.error.URLError("connection refused")

    monkeypatch.setattr(stack_module.urllib.request, "urlopen", fake_urlopen)
    monkeypatch.setattr(stack_module.time, "sleep", lambda _: None)
    with pytest.raises(RuntimeError, match="did not answer"):
        stack._wait_for_data_plane(timeout=0.01)


def test_service_ip_returns_the_first_network_address(monkeypatch, tmp_path: Path) -> None:
    stack = Stack.create(tmp_path / "run")

    def fake_run(cmd, **kwargs):
        if cmd[1] == "compose":
            return subprocess.CompletedProcess(cmd, 0, "container-id\n", "")
        return subprocess.CompletedProcess(cmd, 0, "172.18.0.7\n172.19.0.3\n", "")

    monkeypatch.setattr(stack_module.subprocess, "run", fake_run)
    assert stack.service_ip("api") == "172.18.0.7"


def test_service_ip_refuses_when_the_service_is_absent(monkeypatch, tmp_path: Path) -> None:
    stack = Stack.create(tmp_path / "run")
    monkeypatch.setattr(
        stack_module.subprocess, "run",
        lambda cmd, **kwargs: subprocess.CompletedProcess(cmd, 0, "", ""),
    )
    with pytest.raises(RuntimeError, match="no container"):
        stack.service_ip("api")


def test_existing_dsh_network_without_ownership_is_rejected(monkeypatch,tmp_path):
    monkeypatch.setattr(stack_module.subprocess,'run',lambda cmd,**kw:subprocess.CompletedProcess(cmd,0,'[{"Labels":{},"IPAM":{"Config":[{"Subnet":"172.30.252.0/24"}]}}]',''))
    with pytest.raises(RuntimeError,match='ownership'):
        Stack(tmp_path/'run', 'sysfield-e2e-0123456789', {}, 'key', 'token')._ensure_dsh_network()


def test_failed_preflight_does_not_remove_a_shared_network(monkeypatch,tmp_path):
    calls=[]
    monkeypatch.setattr(stack_module.subprocess,'run',lambda cmd,**kw:calls.append(cmd) or subprocess.CompletedProcess(cmd,0,'',''))
    Stack(tmp_path/'run', 'sysfield-e2e-0123456789', {}, 'key', 'token')._remove_dsh_network()
    assert calls==[]


def test_worker_setting_does_not_inherit_production(tmp_path, monkeypatch):
    monkeypatch.setenv('SYSFIELD_RESOURCE_EXECUTION', 'legacy')
    monkeypatch.setenv('SYSFIELD_RECONCILE_WORKERS', '64')
    monkeypatch.delenv('E2E_RECONCILE_WORKERS', raising=False)
    env = Stack.create(tmp_path).environment()
    assert 'SYSFIELD_RESOURCE_EXECUTION' not in env
    assert env['SYSFIELD_RECONCILE_WORKERS'] == '1'


def test_fixture_requires_verified_image_before_any_host_mutation(tmp_path, monkeypatch):
    monkeypatch.delenv('SYSBOX_IMAGE', raising=False)
    stack = Stack.create(tmp_path)
    calls = []
    monkeypatch.setattr(stack_module, 'check_wireguard_prerequisites', lambda: calls.append('host'))
    def unexpected_mutation(*args, **kwargs):
        raise AssertionError('unit test must never mutate a real stack')
    monkeypatch.setattr(stack, '_compose', unexpected_mutation)
    monkeypatch.setattr(stack, '_ensure_dsh_network', unexpected_mutation)
    with pytest.raises(ValueError, match='SYSBOX_IMAGE'):
        stack.start()
    assert calls == []


def test_fixture_passes_explicit_runtime_and_workers(tmp_path, monkeypatch):
    monkeypatch.setenv('E2E_RECONCILE_WORKERS', '4')
    monkeypatch.setenv('SYSBOX_IMAGE', 'sysbox:verified-fixture')
    env = Stack.create(tmp_path).environment()
    assert 'SYSFIELD_RESOURCE_EXECUTION' not in env
    assert env['SYSFIELD_RECONCILE_WORKERS'] == '4'
    assert env['SYSBOX_IMAGE'] == 'sysbox:verified-fixture'


@pytest.mark.parametrize('workers', ['0', '65', 'invalid'])
def test_resource_fixture_rejects_invalid_workers(tmp_path, monkeypatch, workers):
    monkeypatch.setenv('E2E_RECONCILE_WORKERS', workers)
    with pytest.raises(ValueError):
        Stack.create(tmp_path)


def test_observation_fixture_isolates_blackbox_from_production(tmp_path):
    stack = Stack.create(tmp_path, profiles=('access', 'observe'))
    env = stack.environment()
    assert stack.ports['blackbox'] != 9115
    assert env['E2E_BLACKBOX_PORT'] == str(stack.ports['blackbox'])
    config = stack.prepare_prometheus_config()
    assert f'host.docker.internal:{stack.ports["blackbox"]}' in config.read_text()
    assert 'host.docker.internal:9115' not in config.read_text()


def test_observation_storage_requires_explicit_dedicated_disk(monkeypatch, tmp_path):
    monkeypatch.delenv('E2E_OBSERVATION_STORAGE_ROOT', raising=False)
    stack = Stack.create(tmp_path / 'artifacts', profiles=('access', 'observe'))
    assert stack.environment()['SYSFIELD_OBS_VOLUME_ID'] == stack.observation_volume_id
    assert stack.observation_volume_id
    with pytest.raises(RuntimeError, match='E2E_OBSERVATION_STORAGE_ROOT'):
        stack.prepare_observation_storage()
    monkeypatch.setenv('E2E_OBSERVATION_STORAGE_ROOT', str(tmp_path))
    with pytest.raises(RuntimeError, match='system filesystem'):
        stack.prepare_observation_storage()
    assert not stack.observation_mounted


def test_observation_storage_does_not_reuse_existing_run_path(monkeypatch, tmp_path):
    stack = Stack.create(tmp_path / 'artifacts', profiles=('observe',))
    root = tmp_path / 'disk'; root.mkdir(); (root / stack.project).mkdir()
    monkeypatch.setenv('E2E_OBSERVATION_STORAGE_ROOT', str(root))
    if Path('/dev/shm').is_dir():
        monkeypatch.setenv('E2E_OBSERVATION_STORAGE_ROOT', '/dev/shm')
        owned = Path('/dev/shm') / stack.project
        owned.mkdir()
        try:
            with pytest.raises(FileExistsError):
                stack.prepare_observation_storage()
        finally:
            owned.rmdir()


def test_signed_host_setup_precedes_stack_start(tmp_path, monkeypatch):
    stack = Stack.create(tmp_path)
    monkeypatch.setenv('SYSBOX_IMAGE', 'sysbox:verified-fixture')
    monkeypatch.setattr(stack_module, 'check_wireguard_prerequisites', lambda: None)
    monkeypatch.setattr(stack, '_ensure_dsh_network', lambda: None)
    monkeypatch.setattr(stack, '_check_mounted_configs', lambda: None)
    calls = []
    def fake_run(cmd, **kwargs):
        calls.append(cmd)
        return subprocess.CompletedProcess(cmd, 1 if cmd[:3] == ['ip', 'link', 'show'] else 0, '', '')
    monkeypatch.setattr(stack_module.subprocess, 'run', fake_run)
    stack.start()
    prepare = next(i for i, c in enumerate(calls) if 'prepare' in c)
    enroll = next(i for i, c in enumerate(calls) if 'enroll' in c)
    assert prepare < enroll < len(calls) - 1
    assert stack.environment()['SYSBOX_API_TOKEN'] == ''


def test_capture_diagnostics_never_raises_when_the_stack_is_gone(tmp_path: Path, monkeypatch) -> None:
    stack = Stack.create(tmp_path / "artifacts")

    def gone(*_args, **_kwargs):
        raise RuntimeError("compose is gone")

    monkeypatch.setattr(stack, "_compose", gone)

    stack.capture_diagnostics()

    diagnostics = stack.artifact_dir / "diagnostics"
    assert "compose is gone" in (diagnostics / "platform-postgres.sql").read_text()
    assert "compose is gone" in (diagnostics / "sysbox-postgres.sql").read_text()
    assert (diagnostics / "topologies.jsonl").read_text() == ""
    assert "compose is gone" in (diagnostics / "compose-log-error.txt").read_text()


def test_capture_diagnostics_snapshots_databases_and_observed_topologies(tmp_path: Path, monkeypatch) -> None:
    stack = Stack.create(tmp_path / "artifacts")
    calls: list[tuple[str, ...]] = []

    def compose(*args, check=True, capture_output=False):
        calls.append(args)
        if args[:1] == ("logs",):
            return subprocess.CompletedProcess(args, 0, "compose log", "")
        return subprocess.CompletedProcess(args, 0, "row|value", "")

    monkeypatch.setattr(stack, "_compose", compose)
    (stack.artifact_dir / "state/sysbox/runs/cf-e2e-team-a-g0").mkdir(parents=True)

    observed: list[str] = []

    class FakeResponse:
        def __enter__(self):
            return self

        def __exit__(self, *_exc):
            return False

        def read(self):
            return b'{"name": "cf-e2e-team-a-g0", "status": {"phase": "ready"}}'

    def fake_urlopen(url, timeout=0):
        observed.append(url)
        return FakeResponse()

    monkeypatch.setattr(stack_module.urllib.request, "urlopen", fake_urlopen)

    stack.capture_diagnostics()

    diagnostics = stack.artifact_dir / "diagnostics"
    assert "compose log" in (stack.artifact_dir / "compose.log").read_text()
    assert "row|value" in (diagnostics / "platform-postgres.sql").read_text()
    assert "row|value" in (diagnostics / "sysbox-postgres.sql").read_text()
    assert observed == [f"http://127.0.0.1:{stack.ports['sysbox']}/v1/topologies/cf-e2e-team-a-g0"]
    assert json.loads((diagnostics / "topologies.jsonl").read_text())["status"]["phase"] == "ready"
    assert any(args[:3] == ("exec", "-T", "postgres") for args in calls)
    assert any(args[:3] == ("exec", "-T", "sysbox-postgres") for args in calls)


def test_generated_prometheus_config_readable_with_private_umask(tmp_path):
    import os
    import stat
    mask = os.umask(0o077)
    try:
        stack = Stack.create(tmp_path / 'private-artifacts', profiles=('access', 'observe'))
        target = stack.prepare_prometheus_config()
    finally:
        os.umask(mask)
    assert stat.S_IMODE(target.stat().st_mode) == 0o644
    assert stat.S_IMODE(target.parent.stat().st_mode) == 0o700


def test_recovery_preserves_explicit_agent_identity_without_inheritance(tmp_path,monkeypatch):
    monkeypatch.setenv('SYSBOX_AGENT_ID','production-do-not-use')
    stack=Stack.create(tmp_path)
    assert stack.environment()['SYSBOX_AGENT_ID']=='e2e-'+stack.project
    stack.agent_id='restored-test-agent'
    assert stack.environment()['SYSBOX_AGENT_ID']=='restored-test-agent'


def test_prepared_observation_mount_rejects_identity_or_mount_changes(tmp_path,monkeypatch):
    stack=Stack.create(tmp_path,profiles=('observe',))
    target=tmp_path/'state/campaigns';target.mkdir(parents=True)
    marker=target/'.sysfield-observation-volume';marker.write_text(stack.observation_volume_id+'\n')
    stack.observation_mounted=True
    monkeypatch.setattr(Path,'is_mount',lambda self:self==target)
    stack.prepare_observation_storage()
    marker.write_text('different\n')
    with pytest.raises(RuntimeError,match='identity changed'):
        stack.prepare_observation_storage()


def test_stop_retries_the_observation_unmount_after_async_container_exit(tmp_path, monkeypatch):
    stack = Stack.create(tmp_path, profiles=('observe',))
    stack.observation_mounted = True
    target = stack.artifact_dir / 'state/campaigns'
    results = iter([
        subprocess.CompletedProcess([], 1, stderr='target is busy'),
        subprocess.CompletedProcess([], 0),
    ])
    calls = []

    def fake_run(argv, **kwargs):
        calls.append(argv)
        return next(results)

    monkeypatch.setattr(stack_module.subprocess, 'run', fake_run)
    monkeypatch.setattr(stack_module.time, 'sleep', lambda _: None)
    stack._release_observation_mount(timeout=5)
    assert not stack.observation_mounted
    assert calls == [['umount', str(target)], ['umount', str(target)]]


def test_stop_leaves_the_mount_when_it_never_releases(tmp_path, monkeypatch):
    stack = Stack.create(tmp_path, profiles=('observe',))
    stack.observation_mounted = True
    calls = []
    monkeypatch.setattr(
        stack_module.subprocess, 'run',
        lambda argv, **kwargs: (calls.append(argv), subprocess.CompletedProcess([], 1))[1],
    )
    monkeypatch.setattr(stack_module.time, 'sleep', lambda _: None)
    stack._release_observation_mount(timeout=0)
    assert stack.observation_mounted
    assert len(calls) == 1


def test_stop_releases_the_mount_even_after_a_failed_down(tmp_path, monkeypatch):
    monkeypatch.delenv('E2E_KEEP_STACK', raising=False)
    stack = Stack.create(tmp_path, profiles=('observe',))
    stack.observation_mounted = True
    monkeypatch.setattr(
        stack, '_compose', lambda *args, **kwargs: subprocess.CompletedProcess([], 1)
    )
    released = []
    monkeypatch.setattr(stack, '_release_observation_mount', lambda **kwargs: released.append(True))
    monkeypatch.setattr(stack, '_remove_dsh_network', lambda: None)
    stack.stop()
    assert released == [True]
