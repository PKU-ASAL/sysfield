from __future__ import annotations

import subprocess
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
    assert environment["CYBERFIELD_MASTER_KEY"]
    assert len(environment["CYBERFIELD_WG_CONTROL_TOKEN"]) >= 32
    assert environment["CYBERFIELD_WG_CONTROL_TOKEN"] != environment["CYBERFIELD_MASTER_KEY"]
    assert stack.environment()["CYBERFIELD_WG_CONTROL_TOKEN"] == environment["CYBERFIELD_WG_CONTROL_TOKEN"]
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
            return subprocess.CompletedProcess(cmd, 1, "", "")
        return subprocess.CompletedProcess(cmd, 0, "", "")

    monkeypatch.setattr(stack_module.subprocess, "run", fake_run)
    Stack.create(tmp_path / "run")._ensure_dsh_network()
    assert ["docker", "network", "inspect", stack_module.DSH_NETWORK] in calls
    assert ["docker", "network", "create", "--subnet", stack_module.DSH_SUBNET, stack_module.DSH_NETWORK] in calls


def test_ensure_dsh_network_reuses_existing(monkeypatch, tmp_path: Path) -> None:
    calls: list[list[str]] = []

    def fake_run(cmd, **kwargs):
        calls.append(list(cmd))
        return subprocess.CompletedProcess(cmd, 0, "", "")

    monkeypatch.setattr(stack_module.subprocess, "run", fake_run)
    Stack.create(tmp_path / "run")._ensure_dsh_network()
    assert ["docker", "network", "inspect", stack_module.DSH_NETWORK] in calls
    assert not any(c[:3] == ["docker", "network", "create"] for c in calls)


def test_remove_dsh_network_removes(monkeypatch, tmp_path: Path) -> None:
    calls: list[list[str]] = []

    def fake_run(cmd, **kwargs):
        calls.append(list(cmd))
        return subprocess.CompletedProcess(cmd, 0, "", "")

    monkeypatch.setattr(stack_module.subprocess, "run", fake_run)
    Stack.create(tmp_path / "run")._remove_dsh_network()
    assert ["docker", "network", "rm", stack_module.DSH_NETWORK] in calls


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

    assert calls == [["restart", "cyberfield-wg"]], "only the data plane may be restarted"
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
    assert stack.service_ip("cyberfieldd") == "172.18.0.7"


def test_service_ip_refuses_when_the_service_is_absent(monkeypatch, tmp_path: Path) -> None:
    stack = Stack.create(tmp_path / "run")
    monkeypatch.setattr(
        stack_module.subprocess, "run",
        lambda cmd, **kwargs: subprocess.CompletedProcess(cmd, 0, "", ""),
    )
    with pytest.raises(RuntimeError, match="no container"):
        stack.service_ip("cyberfieldd")
