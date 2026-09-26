from __future__ import annotations

import subprocess
from pathlib import Path

import pytest

from tests.e2e.harness.netns import NetworkNamespace
from tests.e2e.harness.wgconf import rewrite_endpoint

WG_CONF = (
    "[Interface]\nPrivateKey = aGVsbG9oZWxsb2hlbGxvaGVsbG9oZWxsb2g=\nAddress = 100.64.0.7/32\n\n"
    "[Peer]\nPublicKey = cHVibGljcHVibGljcHVibGljcHVibGljcA==\nAllowedIPs = 10.204.5.0/24\n"
    "Endpoint = 127.0.0.1:51820\n"
)


def test_rewrite_endpoint_changes_only_host(tmp_path: Path) -> None:
    wg = tmp_path / "wg0.conf"
    wg.write_text(WG_CONF, encoding="utf-8")
    rewrite_endpoint(wg, "host.docker.internal")
    text = wg.read_text(encoding="utf-8")
    assert "Endpoint = host.docker.internal:51820" in text
    assert "AllowedIPs = 10.204.5.0/24" in text
    assert "Address = 100.64.0.7/32" in text
    assert "127.0.0.1" not in text


def test_rewrite_endpoint_requires_port(tmp_path: Path) -> None:
    wg = tmp_path / "wg0.conf"
    wg.write_text("[Interface]\n\n[Peer]\nEndpoint = 10.0.0.1\n", encoding="utf-8")
    with pytest.raises(ValueError, match="no port"):
        rewrite_endpoint(wg, "host.docker.internal")


class _FakeRunner:
    def __init__(self) -> None:
        self.calls: list[list[str]] = []

    def __call__(self, command, **kwargs):
        self.calls.append(list(command))
        return subprocess.CompletedProcess(command, 0, "", "")


def test_network_namespace_names_are_unique_and_short() -> None:
    names = {NetworkNamespace(runner=_FakeRunner()).name for _ in range(64)}
    assert len(names) == 64
    assert all(len(name) <= 15 for name in names)


def test_network_namespace_setup_and_run_sequence() -> None:
    fake = _FakeRunner()
    with NetworkNamespace(runner=fake) as ns:
        ns.run(["wg-quick", "up", "wg0.conf"])
    host = [c for c in fake.calls if c[:3] != ["ip", "netns", "exec"]]
    assert host[0][:3] == ["ip", "netns", "add"]
    assert host[1][:3] == ["ip", "link", "add"]
    assert any(c[:3] == ["ip", "addr", "add"] for c in host)
    execd = [c[4:] for c in fake.calls if c[:3] == ["ip", "netns", "exec"]]
    assert ["wg-quick", "up", "wg0.conf"] in execd
    assert any(c[:3] == ["ip", "link", "del"] for c in host)
    assert any(c[:3] == ["ip", "netns", "del"] for c in host)


def test_network_namespace_cleans_up_on_exception() -> None:
    fake = _FakeRunner()
    with pytest.raises(RuntimeError, match="boom"):
        with NetworkNamespace(runner=fake):
            raise RuntimeError("boom")
    host = [c for c in fake.calls if c[:3] != ["ip", "netns", "exec"]]
    assert any(c[:3] == ["ip", "link", "del"] for c in host)
    assert any(c[:3] == ["ip", "netns", "del"] for c in host)


def test_network_namespace_setup_failure_raises_and_cleans_up() -> None:
    class FailingAddRunner:
        def __init__(self) -> None:
            self.calls: list[list[str]] = []

        def __call__(self, command, **kwargs):
            self.calls.append(list(command))
            if command[:3] == ["ip", "netns", "add"]:
                return subprocess.CompletedProcess(command, 1, "", "permission denied")
            return subprocess.CompletedProcess(command, 0, "", "")

    runner = FailingAddRunner()
    with pytest.raises(RuntimeError, match="failed"):
        NetworkNamespace(runner=runner).__enter__()
    assert any(c[:3] == ["ip", "link", "del"] for c in runner.calls)
    assert any(c[:3] == ["ip", "netns", "del"] for c in runner.calls)
