"""Safety preconditions for the opt-in protocol probe; no Docker or network IO."""

from copy import deepcopy
import importlib.util
import json
from pathlib import Path
from unittest.mock import Mock

import pytest


SPEC = importlib.util.spec_from_file_location(
    "sysbox_protocol_probe",
    Path(__file__).resolve().parents[1] / "protocol" / "sysbox_probe.py",
)
probe_module = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(probe_module)


@pytest.fixture
def probe(monkeypatch):
    # Bypass construction: these checks need neither a listening socket nor
    # config files. Fail closed if a regression reaches a process or API call.
    instance = object.__new__(probe_module.Probe)
    instance.database = (
        "postgres://fixture:fixture@127.0.0.1:32888/probe?sslmode=disable"
    )
    instance.start = Mock(side_effect=AssertionError("must not start an API"))
    instance.stop = Mock(side_effect=AssertionError("must not stop an API"))
    instance.agent = Mock(side_effect=AssertionError("must not register an agent"))
    instance.call = Mock(side_effect=AssertionError("unexpected API call"))
    monkeypatch.setattr(
        probe_module.subprocess,
        "run",
        Mock(side_effect=AssertionError("must not stop/start Docker")),
    )
    monkeypatch.setattr(
        probe_module.subprocess,
        "Popen",
        Mock(side_effect=AssertionError("must not spawn a process")),
    )
    monkeypatch.setattr(
        probe_module.subprocess,
        "check_output",
        Mock(side_effect=AssertionError("unexpected Docker inspect")),
    )
    return instance


@pytest.mark.parametrize(
    "status,body",
    [
        (200, {"agents": [{"id": "existing-agent"}]}),
        (200, {}),
        (200, {"agents": None}),
        (200, {"agents": {}}),
        (200, []),
        (503, {"agents": []}),
    ],
)
def test_unverified_or_nonempty_agents_refuse_before_registration(probe, status, body):
    # run() starts only its private API, then must check the registry before
    # creating its fake agent or any topology.
    probe.start = Mock()
    probe.call = Mock(return_value=(status, body))
    with pytest.raises(RuntimeError, match="refusing probe"):
        probe.run()
    probe.call.assert_called_once_with("GET", "/v1/agents")
    probe.agent.assert_not_called()
    probe.stop.assert_not_called()
    probe_module.subprocess.run.assert_not_called()
    probe_module.subprocess.Popen.assert_not_called()


def test_explicit_empty_agent_registry_is_accepted(probe):
    probe.call = Mock(return_value=(200, {"agents": []}))
    probe.require_empty_agents()
    probe.call.assert_called_once_with("GET", "/v1/agents")
    probe.agent.assert_not_called()


def valid_container():
    return {
        "Config": {"Labels": {"cyberfield.r1": "true"}, "Env": []},
        "State": {"Running": True},
        "NetworkSettings": {
            "Ports": {"5432/tcp": [{"HostPort": "32888", "HostIp": "127.0.0.1"}]}
        },
        "HostConfig": {
            "PortBindings": {"5432/tcp": [{"HostPort": "32888", "HostIp": "127.0.0.1"}]}
        },
        "Mounts": [{"Type": "volume", "Destination": "/var/lib/postgresql/data"}],
    }


@pytest.mark.parametrize(
    "case",
    [
        "missing-label",
        "wrong-label",
        "stopped",
        "port-mismatch",
        "nonlocal-binding",
        "random-port",
        "missing-configured-port",
        "tmpfs",
        "no-data-mount",
        "custom-pgdata-tmpfs",
    ],
)
def test_unsafe_fault_fixture_rejected_without_stop_or_start(probe, monkeypatch, case):
    info = deepcopy(valid_container())
    if case == "missing-label":
        info["Config"]["Labels"] = None
    elif case == "wrong-label":
        info["Config"]["Labels"]["cyberfield.r1"] = "false"
    elif case == "stopped":
        info["State"]["Running"] = False
    elif case == "port-mismatch":
        info["NetworkSettings"]["Ports"]["5432/tcp"][0]["HostPort"] = "32889"
    elif case == "nonlocal-binding":
        info["NetworkSettings"]["Ports"]["5432/tcp"][0]["HostIp"] = "192.0.2.1"
    elif case == "random-port":
        info["HostConfig"]["PortBindings"]["5432/tcp"][0]["HostPort"] = ""
    elif case == "missing-configured-port":
        info["HostConfig"]["PortBindings"] = {}
    elif case == "tmpfs":
        info["Mounts"][0]["Type"] = "tmpfs"
    elif case == "no-data-mount":
        info["Mounts"] = []
    elif case == "custom-pgdata-tmpfs":
        info["Config"]["Env"] = ["PGDATA=/fixture/postgres/data"]
        info["Mounts"] = [{"Type": "tmpfs", "Destination": "/fixture"}]
    inspect = Mock(return_value=json.dumps([info]).encode())
    monkeypatch.setattr(probe_module.subprocess, "check_output", inspect)
    with pytest.raises(RuntimeError):
        probe.storage_fault("fixture-only")
    inspect.assert_called_once_with(["docker", "inspect", "fixture-only"])
    probe_module.subprocess.run.assert_not_called()
    probe_module.subprocess.Popen.assert_not_called()
    probe.start.assert_not_called()
    probe.stop.assert_not_called()
    probe.call.assert_not_called()
