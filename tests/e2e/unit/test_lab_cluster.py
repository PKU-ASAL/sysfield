from __future__ import annotations

import json
import stat
from pathlib import Path

import pytest

from tests.e2e.infrastructure.firecracker import ProcessIdentity
from tests.e2e.lab.cluster import Cluster
from tests.e2e.lab.config import ClusterConfig
from tests.e2e.unit.test_lab_config import guests


class FakeLauncher:
    def __init__(self):
        self.running: dict[ProcessIdentity, Path] = {}
        self.started: list[str] = []
        self.stopped: list[ProcessIdentity] = []
        self._next = 5000

    def start(self, binary: Path, config: Path, console: Path) -> ProcessIdentity:
        self._next += 1
        process = ProcessIdentity(self._next, self._next * 10)
        self.running[process] = config
        self.started.append(config.parent.name)
        return process

    def owns(self, process: ProcessIdentity, config: Path) -> bool:
        return self.running.get(process) == config

    def stop(self, process: ProcessIdentity, config: Path) -> None:
        if not self.owns(process, config):
            raise RuntimeError("process is not owned by this run; refusing to signal it")
        self.stopped.append(process)
        del self.running[process]


class FakeDisks:
    def __init__(self):
        self.built: list[str] = []

    def build(self, directory: Path, spec, identity: str):
        self.built.append(spec.name)
        root, observation = directory / "root.ext4", directory / "observation.ext4"
        root.write_bytes(b"root"), observation.write_bytes(b"obs")
        (directory / "guest.json").write_text(json.dumps({"ssh_host_public_key": f"ssh-ed25519 KEY-{spec.name}"}))
        return root, observation


class FakeNetwork:
    def __init__(self):
        self.verified: list[tuple[str, str]] = []

    def verify(self, tap: str, bridge: str) -> None:
        self.verified.append((tap, bridge))


class Env:
    def __init__(self, tmp_path: Path):
        self.launcher, self.disks, self.network = FakeLauncher(), FakeDisks(), FakeNetwork()
        self.config = ClusterConfig(name="lab1", state_root=str(tmp_path), bridge="sfw-br01",
                                    netmask="255.255.255.240", guests=guests(), deferred=["worker-c"])

    def cluster(self) -> Cluster:
        return Cluster(self.config, artifacts={"kernel": "/k/vmlinux", "firecracker": "/k/firecracker"},
                       launcher=self.launcher, disks=lambda guest: self.disks, network=self.network)

    @property
    def state(self) -> dict:
        return json.loads((self.config.directory / "state.json").read_text())


@pytest.fixture
def env(tmp_path):
    return Env(tmp_path)


def test_up_starts_the_running_guests_and_records_each_process(env):
    env.cluster().up()
    state = env.state
    assert {g["name"] for g in state["guests"]} == {"cp", "worker-a", "worker-b"}  # worker-c is deferred
    assert all(g["pid"] and g["start_ticks"] and g["stage"] == "running" for g in state["guests"])
    assert {t for t, _ in env.network.verified} == {"sfw-tap05", "sfw-tap01", "sfw-tap02"}
    assert stat.S_IMODE((env.config.directory / "state.json").stat().st_mode) == 0o600


def test_the_boot_config_matches_the_guest(env):
    env.cluster().up()
    config = json.loads((env.config.guest_directory("cp") / "firecracker.json").read_text())
    assert config["boot-source"]["kernel_image_path"] == "/k/vmlinux"
    assert "ip=10.203.254.5:::255.255.255.240:cp:eth0:off" in config["boot-source"]["boot_args"]
    assert config["machine-config"] == {"vcpu_count": 4, "mem_size_mib": 4096}
    assert config["network-interfaces"] == [{"iface_id": "eth0", "guest_mac": "02:00:00:00:00:05",
                                             "host_dev_name": "sfw-tap05"}]


def test_known_hosts_pins_every_started_guest(env):
    env.cluster().up()
    lines = (env.config.directory / "known_hosts").read_text().splitlines()
    assert "10.203.254.5 ssh-ed25519 KEY-cp" in lines and "10.203.254.2 ssh-ed25519 KEY-worker-a" in lines
    assert not any("10.203.254.4" in line for line in lines)


def test_leaving_the_python_process_never_stops_a_guest(env):
    cluster = env.cluster()
    cluster.up()
    cluster.close()
    assert env.launcher.stopped == []
    assert len(env.launcher.running) == 3


def test_up_twice_adopts_running_guests_and_starts_nothing_new(env):
    env.cluster().up()
    before = dict(env.launcher.running)
    env.cluster().up()
    assert env.launcher.running == before and env.disks.built == ["cp", "worker-a", "worker-b"]


def test_a_stopped_guest_restarts_on_its_kept_disks_with_the_same_identity(env):
    env.cluster().up()
    identity = {g["name"]: g["identity"] for g in env.state["guests"]}
    env.cluster().down()
    env.cluster().up()
    assert env.disks.built == ["cp", "worker-a", "worker-b"]  # no disk was rebuilt
    assert {g["name"]: g["identity"] for g in env.state["guests"]} == identity
    assert env.launcher.started.count("cp") == 2


def test_down_stops_only_owned_processes_and_keeps_the_disks(env):
    env.cluster().up()
    env.cluster().down()
    assert len(env.launcher.stopped) == 3 and not env.launcher.running
    assert all(g["stage"] == "stopped" and g["pid"] is None for g in env.state["guests"])
    assert (env.config.guest_directory("cp") / "root.ext4").exists()


def test_a_recycled_pid_is_never_signalled(env):
    env.cluster().up()
    env.launcher.running.clear()  # the recorded processes are gone; their PIDs may belong to anything now
    env.cluster().down()
    assert env.launcher.stopped == []


def test_the_deferred_worker_boots_later_on_request(env):
    cluster = env.cluster()
    cluster.up()
    cluster.up(only=["worker-c"])
    assert {g["name"] for g in env.state["guests"]} == {"cp", "worker-a", "worker-b", "worker-c"}
    assert "10.203.254.4 ssh-ed25519 KEY-worker-c" in (env.config.directory / "known_hosts").read_text().splitlines()


def test_up_rejects_an_unknown_guest_name(env):
    with pytest.raises(ValueError, match="unknown"):
        env.cluster().up(only=["worker-z"])


def test_a_failed_start_leaves_nothing_behind_to_adopt(env):
    def boom(*args):
        raise RuntimeError("launch failed")

    env.launcher.start = boom
    with pytest.raises(RuntimeError, match="launch failed"):
        env.cluster().up()
    assert not env.config.guest_directory("cp").exists()


def test_a_directory_without_a_record_is_never_adopted(env):
    env.config.guest_directory("cp").mkdir(parents=True)
    with pytest.raises(RuntimeError, match="refusing to adopt"):
        env.cluster().up()


def test_status_reports_running_stopped_and_deferred(env):
    cluster = env.cluster()
    assert {s.name: s.state for s in cluster.status()} == {
        "cp": "absent", "worker-a": "absent", "worker-b": "absent", "worker-c": "deferred"}
    cluster.up()
    assert {s.name: s.state for s in cluster.status()}["cp"] == "running"
    cluster.down()
    assert {s.name: s.state for s in cluster.status()}["cp"] == "stopped"


def test_destroy_needs_the_exact_lab_name_and_removes_the_disks(env):
    cluster = env.cluster()
    cluster.up()
    with pytest.raises(ValueError, match="lab1"):
        cluster.destroy("lab2")
    assert (env.config.guest_directory("cp") / "root.ext4").exists() and len(env.launcher.running) == 3
    cluster.destroy("lab1")
    assert not env.config.guest_directory("cp").exists() and not env.launcher.running
    assert not (env.config.directory / "state.json").exists()


def test_destroy_refuses_a_guest_directory_that_is_a_symlink(env, tmp_path):
    cluster = env.cluster()
    cluster.up()
    outside = tmp_path / "outside"
    outside.mkdir()
    (outside / "keep").write_text("x")
    victim = env.config.guest_directory("worker-b")
    for child in victim.iterdir():
        child.unlink()
    victim.rmdir()
    victim.symlink_to(outside)
    with pytest.raises(RuntimeError, match="symlink"):
        cluster.destroy("lab1")
    assert (outside / "keep").exists()
