from __future__ import annotations

import json
from pathlib import Path

import pytest

from tests.e2e.infrastructure.firecracker import FirecrackerProvider, ProcessIdentity
from tests.e2e.infrastructure.workers import WorkerCluster, WorkerSpec, WorkerState
from tests.e2e.suites.multihost import require_two_workers

RUN = "e2e-worker-0000000000aa"


class FakeLauncher:
    def __init__(self, fail: bool = False):
        self.fail = fail
        self.running: dict[ProcessIdentity, Path] = {}
        self.stopped: list[ProcessIdentity] = []
        self._next = 4000

    def start(self, binary: Path, config: Path, console: Path) -> ProcessIdentity:
        if self.fail:
            raise RuntimeError("launch failed")
        self._next += 1
        process = ProcessIdentity(pid=self._next, start_ticks=self._next * 10)
        self.running[process] = config
        return process

    def owns(self, process: ProcessIdentity, config: Path) -> bool:
        return self.running.get(process) == config

    def stop(self, process: ProcessIdentity, config: Path) -> None:
        self.stopped.append(process)
        del self.running[process]


class FakeDisks:
    def build(self, directory: Path, spec: WorkerSpec, identity: str) -> tuple[Path, Path]:
        root, observation = directory / "root.ext4", directory / "observation.ext4"
        root.write_bytes(b"root")
        observation.write_bytes(b"observation")
        return root, observation


class FakeNetwork:
    def __init__(self, missing: str | None = None):
        self.missing = missing

    def verify(self, tap: str, bridge: str) -> None:
        if tap == self.missing:
            raise RuntimeError("tap is not a member of the test bridge")


def spec(name: str = "worker-a", endpoint: str = "10.203.254.2", mac: str = "02:00:00:00:00:01") -> WorkerSpec:
    return WorkerSpec(name, endpoint, mac, 2, 4096)


def make(tmp_path: Path, **overrides):
    launcher = overrides.pop("launcher", FakeLauncher())
    provider = FirecrackerProvider(
        artifacts={"firecracker": {"path": "/opt/fc/firecracker"}, "kernel": {"path": "/opt/fc/vmlinux"}},
        run_root=tmp_path,
        taps=overrides.pop("taps", {"worker-a": "sfw-tap01", "worker-b": "sfw-tap02"}),
        bridge="sfw-br01",
        netmask="255.255.255.240",
        launcher=launcher,
        disks=overrides.pop("disks", FakeDisks()),
        network=overrides.pop("network", FakeNetwork()),
    )
    return provider, launcher


def test_provision_boots_a_guest_bound_to_its_own_tap_address_and_disks(tmp_path):
    provider, launcher = make(tmp_path)
    state = provider.provision(RUN, spec())
    directory = tmp_path / RUN / "worker-a"
    config = json.loads((directory / "firecracker.json").read_text())
    assert state == WorkerState(RUN, "worker-a", "10.203.254.2", state.identity) and state.identity
    assert config["network-interfaces"] == [
        {"iface_id": "eth0", "guest_mac": "02:00:00:00:00:01", "host_dev_name": "sfw-tap01"}]
    assert [d["path_on_host"] for d in config["drives"]] == [
        str(directory / "root.ext4"), str(directory / "observation.ext4")]
    assert config["boot-source"]["kernel_image_path"] == "/opt/fc/vmlinux"
    assert "ip=10.203.254.2:::255.255.255.240:worker-a:eth0:off" in config["boot-source"]["boot_args"]
    assert config["machine-config"] == {"vcpu_count": 2, "mem_size_mib": 4096}
    assert list(launcher.running.values()) == [directory / "firecracker.json"]


def test_each_provisioned_worker_gets_a_distinct_identity(tmp_path):
    provider, _ = make(tmp_path)
    first = provider.provision(RUN, spec())
    second = provider.provision(RUN, spec("worker-b", "10.203.254.3", "02:00:00:00:00:02"))
    assert first.identity != second.identity


def test_provision_refuses_to_adopt_an_existing_worker_directory(tmp_path):
    provider, launcher = make(tmp_path)
    existing = tmp_path / RUN / "worker-a"
    existing.mkdir(parents=True)
    (existing / "foreign").write_text("keep")
    with pytest.raises(RuntimeError, match="already exists"):
        provider.provision(RUN, spec())
    assert (existing / "foreign").read_text() == "keep"
    assert launcher.running == {}


def test_provision_without_a_configured_tap_creates_nothing(tmp_path):
    provider, launcher = make(tmp_path, taps={})
    with pytest.raises(RuntimeError, match="no tap"):
        provider.provision(RUN, spec())
    assert not (tmp_path / RUN).exists() and launcher.running == {}


def test_provision_stops_before_creating_resources_when_the_tap_is_not_ours(tmp_path):
    provider, launcher = make(tmp_path, network=FakeNetwork(missing="sfw-tap01"))
    with pytest.raises(RuntimeError, match="test bridge"):
        provider.provision(RUN, spec())
    assert not (tmp_path / RUN / "worker-a").exists() and launcher.running == {}


@pytest.mark.parametrize("run_id,name", [("../escape", "worker-a"), (RUN, "worker-a/../../x"), (RUN, "")])
def test_provision_rejects_identifiers_that_could_leave_the_run_root(tmp_path, run_id, name):
    provider, launcher = make(tmp_path, taps={name: "sfw-tap01"})
    with pytest.raises(ValueError):
        provider.provision(run_id, spec(name))
    assert list(tmp_path.iterdir()) == [] and launcher.running == {}


def test_failed_launch_removes_the_disks_it_created_and_keeps_the_original_error(tmp_path):
    provider, _ = make(tmp_path, launcher=FakeLauncher(fail=True))
    with pytest.raises(RuntimeError, match="launch failed"):
        provider.provision(RUN, spec())
    directory = tmp_path / RUN / "worker-a"
    assert not (directory / "root.ext4").exists() and not (directory / "observation.ext4").exists()
    assert json.loads((directory / "owner.json").read_text())["stage"] == "failed"


def test_inspect_confirms_a_running_owned_worker(tmp_path):
    provider, _ = make(tmp_path)
    state = provider.provision(RUN, spec())
    assert provider.inspect(state) == state


def test_inspect_still_identifies_the_worker_after_its_guest_powered_off(tmp_path):
    provider, launcher = make(tmp_path)
    state = provider.provision(RUN, spec())
    launcher.running.clear()
    assert provider.inspect(state) == state


def test_inspect_rejects_a_record_that_no_longer_matches_the_expected_owner(tmp_path):
    provider, _ = make(tmp_path)
    state = provider.provision(RUN, spec())
    owner = tmp_path / RUN / "worker-a" / "owner.json"
    record = json.loads(owner.read_text())
    record["identity"] = "someone-else"
    owner.write_text(json.dumps(record))
    with pytest.raises(RuntimeError, match="ownership"):
        provider.inspect(state)


def test_destroy_stops_the_owned_process_and_removes_disks_but_keeps_evidence(tmp_path):
    provider, launcher = make(tmp_path)
    state = provider.provision(RUN, spec())
    directory = tmp_path / RUN / "worker-a"
    (directory / "console.log").write_text("boot")
    provider.destroy(state)
    assert len(launcher.stopped) == 1 and launcher.running == {}
    assert not (directory / "root.ext4").exists() and not (directory / "observation.ext4").exists()
    assert (directory / "console.log").read_text() == "boot"
    assert json.loads((directory / "owner.json").read_text())["stage"] == "destroyed"


def test_destroy_never_signals_a_process_it_cannot_prove_it_started(tmp_path):
    provider, launcher = make(tmp_path)
    state = provider.provision(RUN, spec())
    process = next(iter(launcher.running))
    # The PID now belongs to a process started from another configuration.
    launcher.running[process] = Path("/somewhere/else/firecracker.json")
    provider.destroy(state)
    assert launcher.stopped == [] and process in launcher.running
    assert not (tmp_path / RUN / "worker-a" / "root.ext4").exists()


def test_destroy_changes_nothing_when_ownership_cannot_be_confirmed(tmp_path):
    provider, launcher = make(tmp_path)
    state = provider.provision(RUN, spec())
    foreign = WorkerState(RUN, "worker-a", "10.203.254.2", "someone-else")
    with pytest.raises(RuntimeError, match="ownership"):
        provider.destroy(foreign)
    assert launcher.stopped == [] and (tmp_path / RUN / "worker-a" / "root.ext4").exists()
    assert provider.inspect(state) == state


def test_owner_record_is_private_and_holds_no_key_material(tmp_path):
    provider, _ = make(tmp_path)
    provider.provision(RUN, spec())
    owner = tmp_path / RUN / "worker-a" / "owner.json"
    assert owner.stat().st_mode & 0o077 == 0
    assert set(json.loads(owner.read_text())) == {
        "schema_version", "run_id", "name", "endpoint", "identity", "pid", "start_ticks",
        "config", "root_disk", "observation_disk", "tap", "stage"}


def test_cluster_drives_the_provider_through_a_two_worker_lifecycle(tmp_path):
    provider, launcher = make(tmp_path)
    specs = [spec(), spec("worker-b", "10.203.254.3", "02:00:00:00:00:02")]
    with WorkerCluster(provider, RUN, specs) as workers:
        assert [w.name for w in workers] == ["worker-a", "worker-b"]
        assert len(launcher.running) == 2
    assert launcher.running == {} and len(launcher.stopped) == 2


def test_multihost_suite_refuses_a_single_worker(tmp_path):
    provider, launcher = make(tmp_path)
    with pytest.raises(ValueError, match="exactly two"):
        require_two_workers(provider, RUN, [spec()])
    assert launcher.running == {}
