#!/usr/bin/env python3
"""Launch the original cached OCI image inside a Firecracker guest chroot."""

import json
import os
from pathlib import Path
import pwd
import re
import socket
import subprocess
import sys


ROOT = Path("/opt/cyberfield/oci-root")
CONFIG = Path("/opt/cyberfield/oci-config.json")


def mount_bind(source: str, target: str) -> None:
    destination = ROOT / target.lstrip("/")
    destination.mkdir(parents=True, exist_ok=True)
    subprocess.run(["mount", "--bind", source, str(destination)], check=True)


def configure_hosts() -> None:
    """Provide Docker's per-container hostname mapping inside the OCI rootfs."""
    hostname = socket.gethostname()
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9.-]{0,62}", hostname):
        raise SystemExit("invalid guest hostname")
    addresses = subprocess.check_output(
        ["ip", "-4", "-o", "addr", "show", "dev", "eth0"], text=True)
    match = re.search(r"\binet\s+([0-9]+(?:\.[0-9]+){3})/", addresses)
    if not match:
        raise SystemExit("guest eth0 has no IPv4 address")
    hosts = ROOT / "etc/hosts"
    hosts.parent.mkdir(parents=True, exist_ok=True)
    previous = hosts.read_text(errors="replace") if hosts.is_file() else ""
    lines = [f"{match.group(1)}\t{hostname}", "127.0.0.1\tlocalhost",
             "::1\tlocalhost ip6-localhost ip6-loopback"]
    for line in previous.splitlines():
        names = line.split()[1:]
        if hostname not in names and "localhost" not in names and line not in lines:
            lines.append(line)
    hosts.write_text("\n".join(lines) + "\n")


def main() -> None:
    if os.geteuid() != 0:
        raise SystemExit("OCI guest launcher requires guest root")
    config = json.loads(CONFIG.read_text())
    command = sys.argv[1:] or (config.get("Entrypoint") or []) + (config.get("Cmd") or [])
    if not command:
        raise SystemExit("OCI image has no command")

    for path in ("/proc", "/dev", "/sys"):
        mount_bind(path, path)
    resolver = ROOT / "etc/resolv.conf"
    resolver.parent.mkdir(parents=True, exist_ok=True)
    resolver.write_bytes(Path("/etc/resolv.conf").read_bytes())
    configure_hosts()

    env = dict(item.split("=", 1) for item in config.get("Env") or [] if "=" in item)
    env.setdefault("PATH", "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
    # Node-level Docker env is explicitly repeated on this provisioner. Only
    # named keys are inherited, so the guest OS's HOME/PATH cannot override the
    # original image environment accidentally.
    extra = os.environ.get("CYBERFIELD_OCI_ENV_KEYS", "")
    for key in filter(None, extra.split(",")):
        if not re.fullmatch(r"[A-Z][A-Z0-9_]*", key) or key not in os.environ:
            raise SystemExit("invalid or missing explicit OCI environment key")
        env[key] = os.environ[key]

    workdir = config.get("WorkingDir") or "/"
    user = config.get("User") or ""
    os.chroot(ROOT)
    os.chdir(workdir)
    if user:
        identity = user.split(":", 1)
        account = pwd.getpwnam(identity[0]) if not identity[0].isdigit() else pwd.getpwuid(int(identity[0]))
        gid = int(identity[1]) if len(identity) > 1 and identity[1].isdigit() else account.pw_gid
        os.setgroups([])
        os.setgid(gid)
        os.setuid(account.pw_uid)
    os.execvpe(command[0], command, env)


if __name__ == "__main__":
    main()
