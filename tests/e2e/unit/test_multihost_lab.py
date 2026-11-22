"""Pure parts of the multi-host suite: lab configuration, guest shell and the
settings derived for the control plane and each worker. No VM, SSH or Docker."""
from __future__ import annotations

import hashlib
import json
import subprocess
from pathlib import Path

import pytest

from tests.e2e.harness.multihost import WorkerSecrets, control_environment, worker_environment
from tests.e2e.harness.stack import Stack
from tests.e2e.infrastructure.guest import GuestShell
from tests.e2e.infrastructure.lab import LabConfig


# ── lab configuration ────────────────────────────────────────────────────────

def lab_file(tmp_path: Path, **overrides) -> Path:
    artifacts = {}
    for name in ("firecracker", "kernel", "rootfs"):
        path = tmp_path / name
        path.write_bytes(name.encode())
        artifacts[name] = {"path": str(path), "sha256": hashlib.sha256(name.encode()).hexdigest()}
    (tmp_path / "runs").mkdir(exist_ok=True)
    config = {
        "schema_version": 1, "run_root": str(tmp_path / "runs"), "artifacts": artifacts,
        "network": {"bridge": "sfw-br01", "address": "10.203.254.1", "netmask": "255.255.255.240"},
        "workers": [
            {"name": "worker-a", "address": "10.203.254.2", "mac": "02:00:00:00:00:01", "tap": "sfw-tap01", "vcpu": 2, "memory_mib": 4096},
            {"name": "worker-b", "address": "10.203.254.3", "mac": "02:00:00:00:00:02", "tap": "sfw-tap02", "vcpu": 2, "memory_mib": 4096}],
        "preload_images": ["registry.example/app:1"],
    } | overrides
    path = tmp_path / "lab.json"
    path.write_text(json.dumps(config))
    return path


def test_lab_configuration_is_loaded_with_verified_artifacts(tmp_path):
    lab = LabConfig.load(lab_file(tmp_path))
    assert [w.name for w in lab.workers] == ["worker-a", "worker-b"]
    assert lab.taps == {"worker-a": "sfw-tap01", "worker-b": "sfw-tap02"}
    assert lab.bridge_address == "10.203.254.1" and lab.preload_images == ("registry.example/app:1",)
    assert lab.artifacts["kernel"]["path"] == str(tmp_path / "kernel")
    assert [s.endpoint for s in lab.specs()] == ["10.203.254.2", "10.203.254.3"]


def test_lab_refuses_an_artifact_that_does_not_match_its_digest(tmp_path):
    path = lab_file(tmp_path)
    (tmp_path / "kernel").write_bytes(b"another kernel")
    with pytest.raises(ValueError, match="checksum"):
        LabConfig.load(path)


@pytest.mark.parametrize("change", [
    {"schema_version": 2}, {"workers": []}, {"unexpected": 1},
    {"network": {"bridge": "sfw-br01", "address": "10.203.254.1"}},
])
def test_lab_refuses_malformed_configuration(tmp_path, change):
    with pytest.raises(ValueError):
        LabConfig.load(lab_file(tmp_path, **change))


def test_lab_refuses_workers_sharing_a_tap(tmp_path):
    path = lab_file(tmp_path)
    config = json.loads(path.read_text())
    config["workers"][1]["tap"] = "sfw-tap01"
    path.write_text(json.dumps(config))
    with pytest.raises(ValueError, match="tap"):
        LabConfig.load(path)


def test_lab_refuses_a_run_root_that_does_not_exist(tmp_path):
    with pytest.raises(ValueError, match="run_root"):
        LabConfig.load(lab_file(tmp_path, run_root=str(tmp_path / "absent")))


# ── guest shell ──────────────────────────────────────────────────────────────

class Recorder:
    def __init__(self, returncode=0, stdout=b"out"):
        self.calls, self.returncode, self.stdout = [], returncode, stdout

    def __call__(self, argv, **kwargs):
        self.calls.append((argv, kwargs))
        return subprocess.CompletedProcess(argv, self.returncode, self.stdout, b"boom")


def shell(tmp_path, runner):
    return GuestShell("10.203.254.2", tmp_path / "key", tmp_path / "known_hosts", runner=runner)


def test_guest_commands_pin_the_run_key_and_the_recorded_host_key(tmp_path):
    runner = Recorder()
    assert shell(tmp_path, runner).text("hostname") == "out"
    argv = runner.calls[0][0]
    assert argv[0] == "ssh" and argv[-2:] == ["worker@10.203.254.2", "hostname"]
    options = " ".join(argv)
    for expected in (f"-i {tmp_path / 'key'}", "IdentitiesOnly=yes", "StrictHostKeyChecking=yes",
                     f"UserKnownHostsFile={tmp_path / 'known_hosts'}", "GlobalKnownHostsFile=/dev/null", "BatchMode=yes"):
        assert expected in options


def test_guest_connections_outlast_a_guest_refilling_its_page_cache(tmp_path):
    # Observed in a real run: after `drop_caches` on a loaded host, sshd on the guest
    # needed more than five seconds to send its banner, and the readiness check
    # failed on the connection, not on what it was checking.
    runner = Recorder()
    shell(tmp_path, runner).text("hostname")
    options = " ".join(runner.calls[0][0])
    assert "ConnectTimeout=30" in options


def test_waiting_for_a_guest_treats_a_hung_connection_as_not_ready_yet(tmp_path, monkeypatch):
    outcomes = iter([subprocess.TimeoutExpired("ssh", 45), subprocess.CompletedProcess([], 255, b"", b""),
                     subprocess.CompletedProcess([], 0, b"", b"")])

    def runner(argv, **kwargs):
        outcome = next(outcomes)
        if isinstance(outcome, Exception):
            raise outcome
        return outcome

    monkeypatch.setattr("tests.e2e.infrastructure.guest.time.sleep", lambda _: None)
    shell(tmp_path, runner).wait(timeout=60)
    assert next(outcomes, None) is None


def test_a_failing_guest_command_raises_without_echoing_its_input(tmp_path):
    runner = Recorder(returncode=3)
    with pytest.raises(RuntimeError) as caught:
        shell(tmp_path, runner).run("install-secret", input=b"TOP-SECRET")
    assert "exit 3" in str(caught.value) and "TOP-SECRET" not in str(caught.value)
    assert shell(tmp_path, runner).run("probe", check=False).returncode == 3


def test_guest_file_content_travels_on_stdin_not_the_command_line(tmp_path):
    runner = Recorder()
    shell(tmp_path, runner).write("/opt/x/worker.env", b"TOKEN=abc")
    argv, kwargs = runner.calls[0]
    assert kwargs["input"] == b"TOKEN=abc" and "abc" not in " ".join(argv)
    assert "/opt/x/worker.env" in argv[-1] and "umask 077" in argv[-1]


def test_root_runner_wraps_commands_for_the_namespace_helper(tmp_path):
    runner = Recorder(stdout=b"")
    run = shell(tmp_path, runner).root_runner()
    run(["ip", "netns", "add", "cfns-1 x"], check=False, capture_output=True, text=True)
    argv, kwargs = runner.calls[0]
    assert argv[-1] == "sudo ip netns add 'cfns-1 x'"
    assert "check" not in kwargs and kwargs["text"] is True


# ── derived settings ─────────────────────────────────────────────────────────

SECRETS = {"worker-a": WorkerSecrets("a" * 64, "b" * 64, "e" * 64, "g" * 48, "i" * 32),
           "worker-b": WorkerSecrets("c" * 64, "d" * 64, "f" * 64, "h" * 48, "j" * 32)}


def test_control_plane_is_told_every_workers_sysbox_gateway_and_inventory(tmp_path):
    lab = LabConfig.load(lab_file(tmp_path))
    env = control_environment(lab, SECRETS, backend_image="be:1", web_image="web:1")
    # Each worker runs its own Sysbox; the control plane places topologies on them by name.
    assert json.loads(env["SYSFIELD_SYSBOX_WORKERS_JSON"]) == {
        "worker-a": {"url": "http://10.203.254.2:39876", "token": "g" * 48},
        "worker-b": {"url": "http://10.203.254.3:39876", "token": "h" * 48}}
    assert json.loads(env["SYSFIELD_GATEWAYS_JSON"]) == {
        "worker-a": {"id": "gateway-worker-a", "url": "http://10.203.254.2:39881", "control_token": "a" * 64},
        "worker-b": {"id": "gateway-worker-b", "url": "http://10.203.254.3:39881", "control_token": "c" * 64}}
    assert json.loads(env["SYSFIELD_SUBNET_INVENTORY_URLS"]) == [
        "http://10.203.254.2:39892/network-subnets", "http://10.203.254.3:39892/network-subnets"]
    # The control plane is not an execution host in this layout and runs no Sysbox.
    assert env["COMPOSE_PROFILES"] == ""
    assert not [name for name in env if name.startswith("SYSBOX_")]
    assert env["SYSFIELD_IMAGE"] == "be:1" and env["SYSFIELD_WEB_IMAGE"] == "web:1"
    # Each worker's archive is read over its own link, and its consumer reaches the gateway.
    assert json.loads(env["SYSFIELD_OBSERVATION_WORKERS_JSON"]) == {
        "worker-a": {"url": "http://10.203.254.2:39883", "token": "e" * 64},
        "worker-b": {"url": "http://10.203.254.3:39883", "token": "f" * 64}}
    assert env["SYSFIELD_GATEWAY_HOST_ADDR"] == "10.203.254.1"


def test_worker_settings_describe_one_host_with_its_own_sysbox(tmp_path):
    lab = LabConfig.load(lab_file(tmp_path))
    text = worker_environment(lab.workers[0], lab, SECRETS["worker-a"], sysbox_image="sb:1", backend_image="be:1",
                              tetragon_image="tg:1", observation_volume_id="vol", gateway_port=41002)
    values = dict(line.split("=", 1) for line in text.splitlines())
    assert values["SYSFIELD_NODE_ROLE"] == "worker" and values["SYSBOX_AGENT_ID"] == "worker-a"
    # Its Sysbox API listens on its own management address, with its own token and database.
    assert values["SYSBOX_API_HOST_ADDR"] == "10.203.254.2"
    assert values["SYSBOX_AGENT_API"] == "http://10.203.254.2:39876"
    assert values["SYSBOX_API_TOKEN"] == "g" * 48 and values["SYSBOX_POSTGRES_PASSWORD"] == "i" * 32
    assert "SYSBOX_AGENT_STATE_BACKEND" not in values and "SYSBOX_POSTGRES_HOST_ADDR" not in values
    assert values["SYSFIELD_WG_LISTEN_ADDR"] == "10.203.254.2:39881"
    assert values["SYSFIELD_WG_CONTROL_TOKEN"] == "a" * 64 and values["SYSFIELD_OBS_VOLUME_ID"] == "vol"
    assert values["SYSFIELD_OBSERVATION_LINK_TOKEN"] == "e" * 64
    assert values["SYSFIELD_OBSERVATION_LINK_HOST_ADDR"] == "10.203.254.2"
    assert values["SYSFIELD_OBSERVATION_INGEST_URL"] == "http://10.203.254.1:41002/internal/observation-ingest"
    # Nothing of the control plane, and nothing of another worker.
    for forbidden in ("SYSFIELD_MASTER_KEY", "SYSFIELD_DATABASE_URL", "SYSFIELD_POSTGRES_PASSWORD", "SYSFIELD_SYSBOX_WORKERS_JSON"):
        assert forbidden not in values
    assert "h" * 48 not in text and "10.203.254.3" not in text


def test_stack_accepts_layout_specific_settings_without_losing_its_own(tmp_path):
    stack = Stack.create(tmp_path / "run", profiles=())
    stack.extra_environment = {"SYSBOX_API_HOST_ADDR": "10.203.254.1", "SYSFIELD_GATEWAYS_JSON": "{}"}
    environment = stack.environment()
    assert environment["SYSBOX_API_HOST_ADDR"] == "10.203.254.1" and environment["SYSFIELD_GATEWAYS_JSON"] == "{}"
    assert environment["COMPOSE_PROJECT_NAME"] == stack.project and environment["SYSFIELD_MASTER_KEY"] == stack.master_key


def test_worker_capacity_is_opt_in_so_the_admission_suite_still_meets_the_workers_own_refusal(tmp_path):
    lab = LabConfig.load(lab_file(tmp_path))
    default = json.loads(control_environment(lab, SECRETS, backend_image="be:1", web_image="web:1")["SYSFIELD_SYSBOX_WORKERS_JSON"])
    assert all("capacity" not in worker for worker in default.values())


def test_a_worker_capacity_makes_placement_wait_instead_of_pinning_a_topology_to_a_full_worker(tmp_path):
    """Placement counts environments but a worker admits by CPU; with no capacity a heavy scenario is pinned to a
    worker that then refuses it for good (a topology is never re-placed). A capacity keeps the choice honest."""
    lab = LabConfig.load(lab_file(tmp_path))
    env = control_environment(lab, SECRETS, backend_image="be:1", web_image="web:1", worker_capacity=2)
    registry = json.loads(env["SYSFIELD_SYSBOX_WORKERS_JSON"])
    assert registry == {"worker-a": {"url": "http://10.203.254.2:39876", "token": "g" * 48, "capacity": 2},
                        "worker-b": {"url": "http://10.203.254.3:39876", "token": "h" * 48, "capacity": 2}}


@pytest.mark.parametrize("bad", [-1, 0.5, True])
def test_a_worker_capacity_must_be_a_positive_integer_or_absent(tmp_path, bad):
    lab = LabConfig.load(lab_file(tmp_path))
    with pytest.raises(ValueError, match="capacity"):
        control_environment(lab, SECRETS, backend_image="be:1", web_image="web:1", worker_capacity=bad)
