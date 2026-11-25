from __future__ import annotations

import json
import stat

import pytest

from tests.e2e.lab import cli
from tests.e2e.lab.config import ClusterConfig
from tests.e2e.unit.test_lab_cluster import Env

MEMINFO = "MemTotal: 32000000 kB\nMemAvailable: {avail} kB\nSwapTotal: 8000000 kB\nSwapFree: {swap} kB\n"


@pytest.fixture
def env(tmp_path):
    e = Env(tmp_path)
    e.config.directory.mkdir(parents=True, exist_ok=True)
    e.config.save(e.config.directory / "lab.json")
    return e


def run(env, *argv, meminfo=MEMINFO.format(avail=16_000_000, swap=7_000_000)):
    return cli.main(["--root", env.config.state_root, "--name", env.config.name, *argv],
                    build=lambda config: env.cluster(), meminfo=lambda: meminfo)


def test_status_before_anything_started_says_so(env, capsys):
    assert run(env, "status") == 0
    out = capsys.readouterr().out
    assert "cp" in out and "absent" in out and "deferred" in out


def test_up_without_a_lab_file_explains_how_to_create_one(tmp_path, capsys):
    code = cli.main(["--root", str(tmp_path), "--name", "lab1", "up"], build=lambda c: None, meminfo=lambda: "")
    assert code == 2 and "init" in capsys.readouterr().err


def test_up_then_status_then_down(env, capsys):
    assert run(env, "up") == 0
    assert len(env.launcher.running) == 3
    capsys.readouterr()
    run(env, "status")
    assert capsys.readouterr().out.count("running") == 3
    assert run(env, "down") == 0 and not env.launcher.running


def test_up_boots_a_deferred_worker_by_name(env):
    run(env, "up")
    assert run(env, "up", "--guest", "worker-c") == 0
    assert len(env.launcher.running) == 4


def test_up_refuses_when_the_host_has_too_little_free_memory(env, capsys):
    code = run(env, "up", meminfo=MEMINFO.format(avail=8_000_000, swap=7_000_000))
    assert code == 1 and "memory" in capsys.readouterr().err
    assert not env.launcher.running


def test_memory_is_only_needed_for_guests_that_are_not_already_running(env):
    run(env, "up")
    assert run(env, "up", meminfo=MEMINFO.format(avail=100_000, swap=7_000_000)) == 0


def test_nearly_full_swap_is_reported_but_does_not_block(env, capsys):
    assert run(env, "up", meminfo=MEMINFO.format(avail=16_000_000, swap=200_000)) == 0
    assert "swap" in capsys.readouterr().err


def test_destroy_without_the_confirmation_flag_deletes_nothing(env, capsys):
    run(env, "up")
    assert run(env, "destroy") == 2
    assert env.launcher.running and (env.config.guest_directory("cp") / "root.ext4").exists()
    assert run(env, "destroy", "--yes-destroy", "other") == 2
    assert (env.config.guest_directory("cp") / "root.ext4").exists()
    assert run(env, "destroy", "--yes-destroy", "lab1") == 0
    assert not env.config.guest_directory("cp").exists()


def test_init_writes_a_private_lab_file_and_a_management_key(tmp_path):
    made = []

    def keygen(path):
        made.append(path)
        path.write_text("PRIVATE")
        path.with_suffix(".pub").write_text("ssh-ed25519 AAAA lab")

    artifacts = tmp_path / "worker-lab.json"
    artifacts.write_text(json.dumps({"artifacts": {k: {"path": f"/a/{k}"} for k in ("kernel", "rootfs", "firecracker")}}))
    code = cli.main(["--root", str(tmp_path / "root"), "--name", "lab1", "init", "--artifacts", str(artifacts)],
                    build=lambda c: None, meminfo=lambda: "", keygen=keygen)
    assert code == 0
    directory = tmp_path / "root" / "lab1"
    config = ClusterConfig.load(directory / "lab.json")
    config.validate()
    assert [g.name for g in config.guests] == ["cp", "worker-a", "worker-b", "worker-c"]
    assert config.deferred == ["worker-c"]
    assert stat.S_IMODE((directory / "lab.json").stat().st_mode) == 0o600
    assert made == [directory / "mgmt_key"]
    assert json.loads((directory / "artifacts.json").read_text()) == {
        "kernel": "/a/kernel", "rootfs": "/a/rootfs", "firecracker": "/a/firecracker"}


def test_init_refuses_to_overwrite_an_existing_lab(env, capsys):
    assert run(env, "init") == 2 and "already exists" in capsys.readouterr().err
