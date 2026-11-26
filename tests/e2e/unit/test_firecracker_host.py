from __future__ import annotations

import hashlib
import json
import os
import pwd
import shutil
import subprocess
import sys
import time
from pathlib import Path

import pytest

from tests.e2e.infrastructure.firecracker import ProcessIdentity
from tests.e2e.infrastructure.firecracker_host import OBSERVATION_MOUNT, DebugfsGuestDisks, IpTapInspector, LocalLauncher
from tests.e2e.infrastructure.workers import WorkerSpec

SPEC = WorkerSpec("worker-a", "10.203.254.2", "02:00:00:00:00:01", 2, 4096)
PUBLIC_KEY = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPlaceholderKeyForUnitTestsOnly000000000000000 run-key"


# ── launcher: real processes, a stand-in for the firecracker binary ──────────

def stand_in(tmp_path: Path, body: str) -> Path:
    path = tmp_path / "fake-firecracker"
    path.write_text(f"#!{sys.executable}\nimport sys, time\n{body}\n")
    path.chmod(0o700)
    return path


@pytest.fixture
def launched(tmp_path):
    launcher = LocalLauncher(settle_seconds=0.3)
    config = tmp_path / "firecracker.json"
    config.write_text("{}")
    binary = stand_in(tmp_path, "print('booting', sys.argv[1:], flush=True)\ntime.sleep(60)")
    process = launcher.start(binary, config, tmp_path / "console.log")
    yield launcher, process, config
    if launcher.owns(process, config):
        launcher.stop(process, config)


def test_launcher_starts_the_binary_against_exactly_the_given_config(launched, tmp_path):
    launcher, process, config = launched
    assert launcher.owns(process, config)
    assert f"'--no-api', '--config-file', '{config}'" in (tmp_path / "console.log").read_text()


def test_launcher_does_not_own_the_same_pid_with_another_start_time(launched):
    launcher, process, config = launched
    assert not launcher.owns(ProcessIdentity(process.pid, process.start_ticks + 1), config)


def test_launcher_does_not_own_a_process_started_from_another_config(launched, tmp_path):
    launcher, process, _ = launched
    assert not launcher.owns(process, tmp_path / "other.json")


def test_launcher_stop_ends_the_process(launched):
    launcher, process, config = launched
    launcher.stop(process, config)
    assert not launcher.owns(process, config)
    assert not Path(f"/proc/{process.pid}/cmdline").exists() or not Path(f"/proc/{process.pid}/cmdline").read_bytes()


def test_launcher_refuses_to_stop_a_process_it_does_not_own(launched, tmp_path):
    launcher, process, config = launched
    with pytest.raises(RuntimeError, match="not owned"):
        launcher.stop(process, tmp_path / "other.json")
    assert launcher.owns(process, config)


def test_launcher_reports_a_binary_that_exits_during_startup(tmp_path):
    config = tmp_path / "firecracker.json"
    config.write_text("{}")
    binary = stand_in(tmp_path, "print('bad config', flush=True)\nsys.exit(3)")
    with pytest.raises(RuntimeError, match="exited during startup"):
        LocalLauncher(settle_seconds=0.5).start(binary, config, tmp_path / "console.log")
    assert "bad config" in (tmp_path / "console.log").read_text()


def test_launcher_survives_the_process_that_started_it_being_gone(launched):
    # A second launcher (e.g. a later cleanup run) identifies the same process.
    _, process, config = launched
    other = LocalLauncher()
    assert other.owns(process, config)
    other.stop(process, config)
    deadline = time.monotonic() + 5
    while other.owns(process, config) and time.monotonic() < deadline:
        time.sleep(0.05)
    assert not other.owns(process, config)


# ── tap inspector: real `ip -j -d` output shape, injected because taps need root ──

def tap_json(**overrides) -> str:
    link = {"ifname": "sfw-tap01", "flags": ["NO-CARRIER", "BROADCAST", "MULTICAST", "UP"], "master": "sfw-br01",
            "operstate": "DOWN",
            "linkinfo": {"info_kind": "tun", "info_data": {"type": "tap", "persist": True,
                                                            "user": pwd.getpwuid(os.getuid()).pw_name}}}
    link.update(overrides)
    return json.dumps([link])


def inspector(output: str) -> IpTapInspector:
    return IpTapInspector(run=lambda *args: output)


def test_tap_owned_by_us_on_the_test_bridge_is_accepted():
    inspector(tap_json()).verify("sfw-tap01", "sfw-br01")


@pytest.mark.parametrize("overrides,reason", [
    ({"master": "docker0"}, "bridge"),
    ({"master": None}, "bridge"),
    ({"linkinfo": {"info_kind": "veth"}}, "tap"),
    ({"linkinfo": {"info_kind": "tun", "info_data": {"type": "tap", "user": "someone-else"}}}, "owned"),
    ({"flags": ["BROADCAST", "MULTICAST", "UP", "LOWER_UP"], "operstate": "UP"}, "in use"),
])
def test_tap_that_is_not_ours_or_is_busy_is_rejected(overrides, reason):
    with pytest.raises(RuntimeError, match=reason):
        inspector(tap_json(**overrides)).verify("sfw-tap01", "sfw-br01")


def test_tap_is_looked_up_by_device_name():
    seen = []

    def run(*args):
        seen.append(args)
        return tap_json()
    IpTapInspector(run=run).verify("sfw-tap01", "sfw-br01")
    assert seen == [("-j", "-d", "link", "show", "dev", "sfw-tap01")]


def test_missing_tap_is_rejected():
    def run(*args):
        raise subprocess.CalledProcessError(1, args)
    with pytest.raises(RuntimeError, match="does not exist"):
        IpTapInspector(run=run).verify("sfw-tap01", "sfw-br01")


# ── guest disks: real ext4 images built without root ─────────────────────────

TOOLS = ("mkfs.ext4", "debugfs", "e2fsck", "resize2fs", "ssh-keygen")
needs_tools = pytest.mark.skipif(
    any(shutil.which(tool, path=os.environ.get("PATH", "") + ":/usr/sbin:/sbin") is None for tool in TOOLS),
    reason="e2fsprogs and ssh-keygen are required")


def debugfs(image: Path, command: str) -> str:
    return subprocess.run(["/usr/sbin/debugfs", "-R", command, str(image)],
                          check=True, capture_output=True, text=True).stdout


@pytest.fixture(scope="module")
def template(tmp_path_factory) -> Path:
    base = tmp_path_factory.mktemp("template")
    tree = base / "tree"
    for directory in ("etc/ssh", "home/worker", "var/lib"):
        (tree / directory).mkdir(parents=True)
    (tree / "etc/passwd").write_text("root:x:0:0:root:/root:/bin/bash\nworker:x:1100:1100::/home/worker:/bin/bash\n")
    (tree / "etc/machine-id").write_text("")
    image = base / "template.ext4"
    subprocess.run(["/usr/sbin/mkfs.ext4", "-q", "-F", "-d", str(tree), str(image), "16M"], check=True)
    return image


def builder(template: Path) -> DebugfsGuestDisks:
    return DebugfsGuestDisks(template=template, public_key=PUBLIC_KEY,
                             root_bytes=32 << 20, observation_bytes=16 << 20)


@pytest.fixture
def built(template, tmp_path):
    root, observation = builder(template).build(tmp_path, SPEC, "a" * 32)
    return tmp_path, root, observation


@needs_tools
def test_guest_gets_its_own_hostname_and_machine_id(built, template, tmp_path_factory):
    _, root, _ = built
    other_dir = tmp_path_factory.mktemp("other")
    other_root, _ = builder(template).build(
        other_dir, WorkerSpec("worker-b", "10.203.254.3", "02:00:00:00:00:02", 2, 4096), "b" * 32)
    assert debugfs(root, "cat /etc/hostname") == "worker-a\n"
    first, second = debugfs(root, "cat /etc/machine-id").strip(), debugfs(other_root, "cat /etc/machine-id").strip()
    assert len(first) == 32 and int(first, 16) and first != second


@needs_tools
def test_only_the_run_management_key_can_log_in_as_worker(built):
    _, root, _ = built
    assert debugfs(root, "cat /home/worker/.ssh/authorized_keys") == PUBLIC_KEY + "\n"
    stat = debugfs(root, "stat /home/worker/.ssh/authorized_keys")
    assert "Mode:  0600" in stat and "User:  1100" in stat and "Group:  1100" in stat
    assert "Mode:  0700" in debugfs(root, "stat /home/worker/.ssh")


@needs_tools
def test_each_guest_has_a_fresh_ssh_host_key_recorded_for_strict_checking(built):
    directory, root, _ = built
    guest = json.loads((directory / "guest.json").read_text())
    assert guest["ssh_host_public_key"].startswith("ssh-ed25519 ")
    assert debugfs(root, "cat /etc/ssh/ssh_host_ed25519_key.pub").split()[:2] == guest["ssh_host_public_key"].split()[:2]
    private = debugfs(root, "stat /etc/ssh/ssh_host_ed25519_key")
    assert "Mode:  0600" in private and "User:     0" in private
    assert not list(directory.glob("ssh_host_*")), "host private key must not stay outside the guest disk"


@needs_tools
def test_observation_disk_is_a_separate_labelled_volume_mounted_by_label(built):
    directory, root, observation = built
    guest = json.loads((directory / "guest.json").read_text())
    header = subprocess.run(["/usr/sbin/dumpe2fs", "-h", str(observation)], check=True,
                            capture_output=True, text=True).stdout
    assert f"Filesystem volume name:   {guest['observation_label']}" in header
    assert debugfs(observation, "cat /.sysfield-observation-volume").strip() == guest["observation_volume_id"]
    assert f"LABEL={guest['observation_label']} {OBSERVATION_MOUNT} ext4" in debugfs(root, "cat /etc/fstab")
    assert root != observation and observation.stat().st_size == 16 << 20


@needs_tools
def test_root_disk_is_grown_to_the_requested_size_and_stays_consistent(built):
    _, root, _ = built
    assert root.stat().st_size == 32 << 20
    check = subprocess.run(["/usr/sbin/e2fsck", "-fn", str(root)], capture_output=True, text=True)
    assert check.returncode == 0, check.stdout


@needs_tools
def test_building_a_guest_never_modifies_the_shared_template(template, tmp_path):
    before = hashlib.sha256(template.read_bytes()).hexdigest()
    builder(template).build(tmp_path, SPEC, "c" * 32)
    assert hashlib.sha256(template.read_bytes()).hexdigest() == before


@needs_tools
def test_template_without_a_worker_account_is_rejected(tmp_path):
    tree = tmp_path / "tree"
    (tree / "etc").mkdir(parents=True)
    (tree / "etc/passwd").write_text("root:x:0:0:root:/root:/bin/bash\n")
    image = tmp_path / "template.ext4"
    subprocess.run(["/usr/sbin/mkfs.ext4", "-q", "-F", "-d", str(tree), str(image), "16M"], check=True)
    target = tmp_path / "guest"
    target.mkdir()
    with pytest.raises(RuntimeError, match="worker account"):
        builder(image).build(target, SPEC, "d" * 32)
