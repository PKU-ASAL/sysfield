from __future__ import annotations

import dataclasses
import json
import stat

import pytest

from tests.e2e.lab.config import ClusterConfig, Guest

GIB = 1 << 30


def guests() -> list[Guest]:
    return [
        Guest("cp", "control", "10.203.254.5", "02:00:00:00:00:05", "sfw-tap05", 4, 4096, 40 * GIB, 1 * GIB),
        Guest("worker-a", "worker", "10.203.254.2", "02:00:00:00:00:01", "sfw-tap01", 4, 4096, 16 * GIB, 8 * GIB),
        Guest("worker-b", "worker", "10.203.254.3", "02:00:00:00:00:02", "sfw-tap02", 4, 4096, 16 * GIB, 8 * GIB),
        Guest("worker-c", "worker", "10.203.254.4", "02:00:00:00:00:03", "sfw-tap03", 4, 4096, 16 * GIB, 8 * GIB),
    ]


def sample(**over) -> ClusterConfig:
    base = dict(name="lab1", state_root="/data01/sysfield-lab", bridge="sfw-br01", netmask="255.255.255.240",
                guests=guests(), deferred=["worker-c"])
    return ClusterConfig(**{**base, **over})


def replace_guest(config: ClusterConfig, target: str, **over) -> list[Guest]:
    return [dataclasses.replace(g, **over) if g.name == target else g for g in config.guests]


def test_a_valid_cluster_round_trips_through_lab_json(tmp_path):
    config = sample(state_root=str(tmp_path))
    config.validate()
    path = tmp_path / "lab.json"
    config.save(path)
    assert ClusterConfig.load(path) == config
    assert stat.S_IMODE(path.stat().st_mode) == 0o600


def test_load_rejects_an_unknown_schema_version(tmp_path):
    path = tmp_path / "lab.json"
    sample().save(path)
    data = json.loads(path.read_text())
    data["schema_version"] = 99
    path.write_text(json.dumps(data))
    with pytest.raises(ValueError, match="schema"):
        ClusterConfig.load(path)


def test_there_is_exactly_one_control_guest():
    with pytest.raises(ValueError, match="one control"):
        sample(guests=[g for g in guests() if g.role != "control"]).validate()
    config = sample()
    with pytest.raises(ValueError, match="one control"):
        sample(guests=replace_guest(config, "worker-a", role="control")).validate()


@pytest.mark.parametrize("field,value", [("address", "10.203.254.5"), ("mac", "02:00:00:00:00:05"),
                                         ("tap", "sfw-tap05")])
def test_addresses_macs_and_taps_are_unique(field, value):
    config = sample()
    with pytest.raises(ValueError, match="unique"):
        sample(guests=replace_guest(config, "worker-a", **{field: value})).validate()


def test_names_are_unique_and_shell_safe():
    config = sample()
    with pytest.raises(ValueError, match="unique"):
        sample(guests=[*config.guests, dataclasses.replace(config.guests[1], address="10.203.254.9",
                                                          mac="02:00:00:00:00:09", tap="sfw-tap09")]).validate()
    for bad in ("Worker-A", "w", "worker a", "../x", "worker-a;rm"):
        with pytest.raises(ValueError, match="name"):
            sample(guests=replace_guest(config, "worker-a", name=bad)).validate()
    with pytest.raises(ValueError, match="name"):
        sample(name="Lab/1").validate()


def test_addresses_must_be_private_and_inside_the_bridge_network():
    config = sample()
    with pytest.raises(ValueError, match="private"):
        sample(guests=replace_guest(config, "worker-a", address="8.8.8.8")).validate()
    with pytest.raises(ValueError, match="bridge network"):
        sample(guests=replace_guest(config, "worker-a", address="10.203.255.2")).validate()


def test_macs_must_be_locally_administered_unicast():
    with pytest.raises(ValueError, match="MAC"):
        sample(guests=replace_guest(sample(), "worker-a", mac="01:00:00:00:00:01")).validate()


def test_deferred_names_workers_only_and_leaves_one_running():
    with pytest.raises(ValueError, match="deferred"):
        sample(deferred=["cp"]).validate()
    with pytest.raises(ValueError, match="deferred"):
        sample(deferred=["worker-z"]).validate()
    with pytest.raises(ValueError, match="deferred"):
        sample(deferred=["worker-a", "worker-b", "worker-c"]).validate()
    sample(deferred=[]).validate()


def test_the_running_set_excludes_deferred_guests():
    config = sample()
    assert [g.name for g in config.running()] == ["cp", "worker-a", "worker-b"]
    assert config.guest("worker-c").role == "worker"
    with pytest.raises(KeyError):
        config.guest("nope")


def test_memory_budget_is_stated_and_checked_against_what_is_free():
    config = sample()
    assert config.total_memory_mib() == 4 * 4096
    assert config.total_memory_mib(running_only=True) == 3 * 4096
    config.validate(host_free_mib=15_000)
    with pytest.raises(ValueError, match="memory"):
        config.validate(host_free_mib=12_000)  # 12288 running MiB is more than 85% of it


def test_resource_limits_are_sane():
    with pytest.raises(ValueError, match="resource"):
        sample(guests=replace_guest(sample(), "worker-a", memory_mib=256)).validate()
    with pytest.raises(ValueError, match="resource"):
        sample(guests=replace_guest(sample(), "cp", vcpu=0)).validate()


def test_directories_live_under_the_state_root_by_lab_and_guest_name(tmp_path):
    config = sample(state_root=str(tmp_path))
    assert str(config.directory) == f"{tmp_path}/lab1"
    assert str(config.guest_directory("cp")) == f"{tmp_path}/lab1/guests/cp"
