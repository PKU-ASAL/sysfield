"""Host-side adapters for the Firecracker worker provider.

Nothing here needs root: guests run as the invoking user on operator-prepared
taps, and disks are assembled with e2fsprogs on plain files. No host mount,
network, firewall or service is changed.
"""
from __future__ import annotations

import ctypes
import hashlib
import json
import os
import pwd
import re
import select
import shutil
import signal
import subprocess
import tempfile
from pathlib import Path
from typing import Callable

from tests.e2e.infrastructure.firecracker import ProcessIdentity
from tests.e2e.infrastructure.workers import WorkerSpec

# The worker stack looks for its observation disk at `${SYSFIELD_DATA_DIR}/campaigns`, whose default is
# /var/lib/sysfield-worker (scripts/worker_join.py). The template mounts it there so the default data dir works.
OBSERVATION_MOUNT = "/var/lib/sysfield-worker/campaigns"
VOLUME_MARKER = ".sysfield-observation-volume"
_TOOL_PATH = os.environ.get("PATH", "") + ":/usr/sbin:/sbin"


def _tool(name: str) -> str:
    path = shutil.which(name, path=_TOOL_PATH)
    if path is None:
        raise RuntimeError(f"{name} is required to build worker disks")
    return path


class LocalLauncher:
    """Starts Firecracker and later recognises that exact process again.

    Ownership is the PID, its kernel start time and the config path in its
    command line together, so a recycled PID or another VM is never signalled.
    """

    def __init__(self, settle_seconds: float = 1.0, stop_timeout: float = 10.0):
        self.settle_seconds, self.stop_timeout = settle_seconds, stop_timeout
        self._children: dict[ProcessIdentity, subprocess.Popen] = {}

    def start(self, binary: Path, config: Path, console: Path) -> ProcessIdentity:
        with open(console, "ab") as log:
            child = subprocess.Popen([str(binary), "--no-api", "--config-file", str(config)],
                                     stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT,
                                     start_new_session=True, cwd=config.parent)
        try:
            status = child.wait(timeout=self.settle_seconds)
        except subprocess.TimeoutExpired:
            status = None
        if status is not None:
            raise RuntimeError(f"firecracker exited during startup with status {status}; see {console}")
        process = ProcessIdentity(child.pid, _start_ticks(child.pid))
        self._children[process] = child
        return process

    def owns(self, process: ProcessIdentity, config: Path) -> bool:
        try:
            fields = Path(f"/proc/{process.pid}/stat").read_text().rsplit(")", 1)[1].split()
            argv = Path(f"/proc/{process.pid}/cmdline").read_bytes().split(b"\0")
        except (OSError, IndexError):
            return False
        if fields[0] == "Z" or int(fields[19]) != process.start_ticks:
            return False
        wanted = os.fsencode(str(config))
        return any(a == b"--config-file" and b == wanted for a, b in zip(argv, argv[1:]))

    def stop(self, process: ProcessIdentity, config: Path) -> None:
        refusal = RuntimeError("process is not owned by this run; refusing to signal it")
        try:
            descriptor = _pidfd_open(process.pid)
        except OSError:
            raise refusal from None
        try:
            # Checked after pinning the process, so the PID cannot be recycled in between.
            if not self.owns(process, config):
                raise refusal
            _pidfd_signal(descriptor, signal.SIGTERM)
            if not _exited(descriptor, self.stop_timeout):
                _pidfd_signal(descriptor, signal.SIGKILL)
                if not _exited(descriptor, 5.0):
                    raise RuntimeError("firecracker process did not exit after SIGKILL")
        finally:
            os.close(descriptor)
        child = self._children.pop(process, None)
        if child is not None:
            child.wait(timeout=5)


def _start_ticks(pid: int) -> int:
    return int(Path(f"/proc/{pid}/stat").read_text().rsplit(")", 1)[1].split()[19])


def _syscall(number: int, *args) -> int:
    libc = ctypes.CDLL(None, use_errno=True)
    result = libc.syscall(number, *args)
    if result < 0:
        raise OSError(ctypes.get_errno(), os.strerror(ctypes.get_errno()))
    return result


def _pidfd_open(pid: int) -> int:
    # Some Python builds omit the wrappers; these syscall numbers are the same on every Linux architecture.
    if hasattr(os, "pidfd_open"):
        return os.pidfd_open(pid)
    return _syscall(434, ctypes.c_int(pid), ctypes.c_uint(0))


def _pidfd_signal(descriptor: int, signum: int) -> None:
    if hasattr(signal, "pidfd_send_signal"):
        signal.pidfd_send_signal(descriptor, signum)
    else:
        _syscall(424, ctypes.c_int(descriptor), ctypes.c_int(signum), None, ctypes.c_uint(0))


def _exited(descriptor: int, timeout: float) -> bool:
    poller = select.poll()
    poller.register(descriptor, select.POLLIN)
    return bool(poller.poll(timeout * 1000))


class IpTapInspector:
    """Read-only check that a tap is ours, on the test bridge, and idle."""

    def __init__(self, run: Callable[..., str] | None = None):
        self.run = run or (lambda *args: subprocess.run(
            [shutil.which("ip", path=_TOOL_PATH) or "ip", *args], check=True, capture_output=True, text=True).stdout)

    def verify(self, tap: str, bridge: str) -> None:
        try:
            link = json.loads(self.run("-j", "-d", "link", "show", "dev", tap))[0]
        except (subprocess.CalledProcessError, ValueError, IndexError):
            raise RuntimeError(f"{tap} does not exist; the operator must prepare it") from None
        info = link.get("linkinfo") or {}
        data = info.get("info_data") or {}
        if info.get("info_kind") != "tun" or data.get("type") != "tap":
            raise RuntimeError(f"{tap} is not a tap device")
        if link.get("master") != bridge:
            raise RuntimeError(f"{tap} is not attached to the test bridge {bridge}")
        if str(data.get("user")) not in {pwd.getpwuid(os.getuid()).pw_name, str(os.getuid())}:
            raise RuntimeError(f"{tap} is not owned by the current user")
        if "LOWER_UP" in link.get("flags", []):
            raise RuntimeError(f"{tap} is already in use by another process")


class DebugfsGuestDisks:
    """Builds a private root disk and observation disk for one guest.

    The shared template is only read. Per-guest identity (hostname, machine-id,
    SSH host key, management key, observation volume) is written into the copy
    and read back, because debugfs reports failed commands with exit status 0.
    """

    def __init__(self, *, template: Path, public_key: str, root_bytes: int, observation_bytes: int):
        self.template, self.public_key = Path(template), public_key.strip()
        self.root_bytes, self.observation_bytes = root_bytes, observation_bytes

    def build(self, directory: Path, spec: WorkerSpec, identity: str) -> tuple[Path, Path]:
        uid, gid = self._worker_account()
        root, observation = directory / "root.ext4", directory / "observation.ext4"
        volume_id = hashlib.sha256(f"observation:{identity}".encode()).hexdigest()[:32]
        machine_id = hashlib.sha256(f"machine:{identity}".encode()).hexdigest()[:32]
        label = f"sfw-{volume_id[:12]}"

        _run("cp", "--sparse=always", "--reflink=auto", str(self.template), str(root))
        root.chmod(0o600)
        if self.root_bytes > root.stat().st_size:
            os.truncate(root, self.root_bytes)
            if subprocess.run([_tool("e2fsck"), "-fp", str(root)], capture_output=True).returncode > 1:
                raise RuntimeError("worker root disk failed its filesystem check")
            _run(_tool("resize2fs"), str(root))

        with tempfile.TemporaryDirectory(dir=directory, prefix="staging-") as raw:
            staging = Path(raw)
            key = staging / "ssh_host_ed25519_key"
            _run(_tool("ssh-keygen"), "-q", "-t", "ed25519", "-N", "", "-C", spec.name, "-f", str(key))
            host_public_key = key.with_suffix(".pub").read_text().strip()
            _populate(root, staging, directories=[
                ("/home/worker/.ssh", 0o700, uid, gid),
                (str(Path(OBSERVATION_MOUNT).parent), 0o755, 0, 0),
                (OBSERVATION_MOUNT, 0o755, 0, 0),
            ], files=[
                ("/etc/hostname", f"{spec.name}\n".encode(), 0o644, 0, 0),
                ("/etc/hosts", f"127.0.0.1 localhost\n127.0.1.1 {spec.name}\n".encode(), 0o644, 0, 0),
                ("/etc/machine-id", f"{machine_id}\n".encode(), 0o444, 0, 0),
                ("/etc/fstab", f"LABEL={label} {OBSERVATION_MOUNT} ext4 "
                               "defaults,nofail,x-systemd.device-timeout=30s 0 2\n".encode(), 0o644, 0, 0),
                ("/etc/ssh/ssh_host_ed25519_key", key.read_bytes(), 0o600, 0, 0),
                ("/etc/ssh/ssh_host_ed25519_key.pub", f"{host_public_key}\n".encode(), 0o644, 0, 0),
                ("/home/worker/.ssh/authorized_keys", f"{self.public_key}\n".encode(), 0o600, uid, gid),
            ])

            with open(observation, "wb") as stream:
                stream.truncate(self.observation_bytes)
            observation.chmod(0o600)
            _run(_tool("mkfs.ext4"), "-q", "-F", "-L", label, "-E", "root_owner=0:0", str(observation))
            _populate(observation, staging, directories=[], files=[
                (f"/{VOLUME_MARKER}", f"{volume_id}\n".encode(), 0o644, 0, 0)])

        guest = directory / "guest.json"
        guest.write_text(json.dumps({
            "hostname": spec.name, "machine_id": machine_id, "ssh_host_public_key": host_public_key,
            "observation_label": label, "observation_volume_id": volume_id,
            "observation_mount": OBSERVATION_MOUNT}, indent=2))
        guest.chmod(0o600)
        return root, observation

    def _worker_account(self) -> tuple[int, int]:
        passwd = _debugfs(self.template, "cat /etc/passwd").decode(errors="replace")
        for line in passwd.splitlines():
            fields = line.split(":")
            if len(fields) >= 4 and fields[0] == "worker" and fields[2].isdigit() and fields[3].isdigit():
                return int(fields[2]), int(fields[3])
        raise RuntimeError("worker template has no worker account; rebuild it from deploy/test/worker-vm")


def _run(*argv: str) -> None:
    result = subprocess.run(argv, capture_output=True, text=True)
    if result.returncode != 0:
        raise RuntimeError(f"{Path(argv[0]).name} failed: {result.stderr.strip()[-400:]}")


def _debugfs(image: Path, command: str) -> bytes:
    return subprocess.run([_tool("debugfs"), "-R", command, str(image)], check=True, capture_output=True).stdout


def _populate(image: Path, staging: Path, *, directories, files) -> None:
    script = []
    for path, mode, uid, gid in directories:
        script += [f"mkdir {path}", f"sif {path} mode 04{mode:04o}", f"sif {path} uid {uid}", f"sif {path} gid {gid}"]
    for index, (path, content, mode, uid, gid) in enumerate(files):
        source = staging / f"file-{image.stem}-{index}"
        source.write_bytes(content)
        script += [f"rm {path}", f"write {source} {path}", f"sif {path} mode 010{mode:04o}",
                   f"sif {path} uid {uid}", f"sif {path} gid {gid}"]
    commands = staging / f"commands-{image.stem}"
    commands.write_text("\n".join(script) + "\n")
    _run(_tool("debugfs"), "-w", "-f", str(commands), str(image))
    for path, content, mode, uid, gid in files:
        if _debugfs(image, f"cat {path}") != content:
            raise RuntimeError(f"guest file {path} was not written")
        _verify_owner(image, path, mode, uid, gid)
    for path, mode, uid, gid in directories:
        _verify_owner(image, path, mode, uid, gid)


def _verify_owner(image: Path, path: str, mode: int, uid: int, gid: int) -> None:
    stat = _debugfs(image, f"stat {path}").decode(errors="replace")
    found = re.search(r"Mode:\s+(\d+).*?User:\s+(\d+)\s+Group:\s+(\d+)", stat, re.S)
    if not found or (int(found[1], 8), int(found[2]), int(found[3])) != (mode, uid, gid):
        raise RuntimeError(f"guest path {path} has unexpected ownership or mode")
