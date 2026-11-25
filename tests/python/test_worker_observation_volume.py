"""The observation disk must be exactly where the worker stack will look.

Capture writes under `${SYSFIELD_DATA_DIR}/campaigns` and only onto the dedicated volume: its gate checks the mount and
the volume marker. When the disk is mounted elsewhere nothing is written and nothing is logged — a worker looks
healthy while its evidence silently disappears (2026-11-25 lab: default data dir vs. a disk at /var/lib/sysfield/campaigns).
"""
import subprocess
import sys
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import worker_preflight as pre  # noqa: E402


def done(code=0, out="", err=""):
    return subprocess.CompletedProcess([], code, out, err)


ENV = {"SYSFIELD_DATA_DIR": "/var/lib/sysfield-worker", "SYSFIELD_OBS_VOLUME_ID": "v-1"}


def host(mount_point):
    def run(command):
        assert command[:1] == ["findmnt"], command
        return done(0, f"{mount_point}\n") if mount_point else done(1, "")
    return run


def read(marker):
    def reader(path):
        assert path == "/var/lib/sysfield-worker/campaigns/.sysfield-observation-volume"
        if marker is None:
            raise FileNotFoundError(path)
        return marker + "\n"
    return reader


def test_a_correctly_mounted_volume_passes():
    checks = pre.observation_volume(host("/var/lib/sysfield-worker/campaigns"), ENV, read=read("v-1"))
    assert [(c.name, c.status) for c in checks] == [("observation volume", pre.OK)]


def test_a_disk_mounted_elsewhere_fails_with_the_expected_path():
    """The exact lab failure: the disk sat at /var/lib/sysfield/campaigns, so capture wrote nothing."""
    checks = pre.observation_volume(host("/var/lib/sysfield/campaigns"), ENV, read=read("v-1"))
    assert checks[0].status == pre.FAIL
    assert "/var/lib/sysfield-worker/campaigns" in checks[0].detail and "silently" in checks[0].detail


def test_a_subdirectory_of_the_root_filesystem_fails():
    checks = pre.observation_volume(host("/"), ENV, read=read("v-1"))
    assert checks[0].status == pre.FAIL


def test_a_missing_or_wrong_marker_fails():
    mount = host("/var/lib/sysfield-worker/campaigns")
    assert pre.observation_volume(mount, ENV, read=read(None))[0].status == pre.FAIL
    wrong = pre.observation_volume(mount, ENV, read=read("other-host"))
    assert wrong[0].status == pre.FAIL and "another host" in wrong[0].detail


def test_a_worker_without_observation_is_not_checked():
    assert pre.observation_volume(host("/"), {"SYSFIELD_DATA_DIR": "/var/lib/sysfield-worker"}) == []


def test_the_check_runs_as_part_of_preflight(monkeypatch):
    monkeypatch.setattr(pre, "_read_text", read("v-1"))

    def run(command):
        if command[:2] == ["docker", "version"]:
            return done(1, "", "no daemon")
        if command[:1] == ["timedatectl"]:
            return done(0, "yes\n")
        return host("/var/lib/sysfield-worker/campaigns")(command)
    checks = pre.run_checks(compose_run=lambda *a: pytest.fail("no compose without a daemon"), env=ENV, release={},
                            run=run)
    status = {c.name: c.status for c in checks}
    assert status["docker"] == pre.FAIL and status["observation volume"] == pre.OK
