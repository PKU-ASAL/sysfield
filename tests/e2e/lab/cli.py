"""``python -m tests.e2e.lab``: init, up, status, down, destroy.

The lab lives in ``<root>/<name>/``. ``up`` leaves the guests running when it
returns; only ``destroy --yes-destroy <name>`` deletes anything.
"""
from __future__ import annotations

import argparse
import json
import subprocess
import sys
from pathlib import Path
from typing import Callable

from tests.e2e.lab.cluster import Cluster
from tests.e2e.lab.config import MEMORY_SHARE, ClusterConfig, Guest

DEFAULT_ROOT = "/data01/sysfield-lab"
DEFAULT_ARTIFACTS = "/data01/sysfield-worker-e2e/worker-lab-elastic.json"
GIB = 1 << 30
SWAP_WARNING_FREE_SHARE = 0.10


def default_config(root: str, name: str) -> ClusterConfig:
    def guest(n, role, ip, mac, tap, root_gib, obs_gib):
        return Guest(n, role, f"10.203.254.{ip}", f"02:00:00:00:00:{mac:02x}", tap, 4, 4096, root_gib * GIB, obs_gib * GIB)

    return ClusterConfig(
        name=name, state_root=root, bridge="sfw-br01", netmask="255.255.255.240",
        guests=[guest("cp", "control", 5, 5, "sfw-tap05", 40, 1),
                guest("worker-a", "worker", 2, 1, "sfw-tap01", 16, 8),
                guest("worker-b", "worker", 3, 2, "sfw-tap02", 16, 8),
                guest("worker-c", "worker", 4, 3, "sfw-tap03", 16, 8)],
        deferred=["worker-c"])


def _read_meminfo() -> str:
    return Path("/proc/meminfo").read_text()


def _meminfo_kib(text: str, key: str) -> int | None:
    for line in text.splitlines():
        if line.startswith(key + ":"):
            return int(line.split()[1])
    return None


def _generate_key(path: Path) -> None:
    subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "sysfield-lab", "-f", str(path)], check=True)


def _build_cluster(config: ClusterConfig) -> Cluster:
    from tests.e2e.infrastructure.firecracker_host import DebugfsGuestDisks, IpTapInspector, LocalLauncher

    artifacts = json.loads((config.directory / "artifacts.json").read_text())
    public_key = (config.directory / "mgmt_key.pub").read_text()
    return Cluster(config, artifacts=artifacts, launcher=LocalLauncher(settle_seconds=2.0),
                   disks=lambda g: DebugfsGuestDisks(template=Path(artifacts["rootfs"]), public_key=public_key,
                                                     root_bytes=g.root_bytes, observation_bytes=g.observation_bytes),
                   network=IpTapInspector())


def main(argv: list[str] | None = None, *, build: Callable[[ClusterConfig], Cluster] = _build_cluster,
         meminfo: Callable[[], str] = _read_meminfo, keygen: Callable[[Path], None] = _generate_key) -> int:
    parser = argparse.ArgumentParser(prog="python -m tests.e2e.lab", description=__doc__)
    parser.add_argument("--root", default=DEFAULT_ROOT, help="state root (default %(default)s)")
    parser.add_argument("--name", default="lab1", help="lab name (default %(default)s)")
    commands = parser.add_subparsers(dest="command", required=True)
    init = commands.add_parser("init", help="write lab.json, a management key and artifacts.json")
    init.add_argument("--artifacts", default=DEFAULT_ARTIFACTS, help="worker lab JSON that lists kernel/rootfs/firecracker")
    up = commands.add_parser("up", help="start the guests and leave them running")
    up.add_argument("--guest", action="append", help="start only this guest (may name the deferred worker)")
    commands.add_parser("status", help="show every guest")
    commands.add_parser("down", help="stop the guests, keep their disks")
    destroy = commands.add_parser("destroy", help="stop and delete all guest disks")
    destroy.add_argument("--yes-destroy", metavar="NAME", help="the lab name, repeated, to confirm")
    args = parser.parse_args(argv)

    directory = Path(args.root) / args.name
    lab_file = directory / "lab.json"

    if args.command == "init":
        return _init(args, directory, lab_file, keygen)
    if not lab_file.is_file():
        print(f"no lab at {lab_file}; create it with: python -m tests.e2e.lab --root {args.root} "
              f"--name {args.name} init", file=sys.stderr)
        return 2
    config = ClusterConfig.load(lab_file)
    config.validate()
    if args.command == "destroy" and args.yes_destroy != config.name:
        print(f"refusing to destroy: pass --yes-destroy {config.name} to confirm; nothing was removed", file=sys.stderr)
        return 2
    cluster = build(config)
    try:
        if args.command == "status":
            for s in cluster.status():
                print(f"{s.name:10} {s.role:8} {s.address:14} {s.state}")
        elif args.command == "up":
            return _up(cluster, config, args.guest, meminfo)
        elif args.command == "down":
            cluster.down()
            print("guests stopped; disks kept")
        elif args.command == "destroy":
            cluster.destroy(args.yes_destroy)
            print(f"lab {config.name} destroyed")
    except (RuntimeError, ValueError) as error:
        print(f"error: {error}", file=sys.stderr)
        return 1
    finally:
        cluster.close()
    return 0


def _up(cluster: Cluster, config: ClusterConfig, only: list[str] | None, meminfo: Callable[[], str]) -> int:
    targets = only if only is not None else [g.name for g in config.running()]
    states = {s.name: s.state for s in cluster.status()}
    need = sum(config.guest(n).memory_mib for n in targets if n in states and states[n] != "running")
    text = meminfo()
    available = _meminfo_kib(text, "MemAvailable")
    if need and available is not None and need > available // 1024 * MEMORY_SHARE:
        print(f"error: memory: starting {need} MiB of guests needs more than {int(MEMORY_SHARE * 100)}% of the "
              f"{available // 1024} MiB the host has available; free memory or stop something first", file=sys.stderr)
        return 1
    swap_total, swap_free = _meminfo_kib(text, "SwapTotal"), _meminfo_kib(text, "SwapFree")
    if swap_total and swap_free is not None and swap_free < swap_total * SWAP_WARNING_FREE_SHARE:
        print(f"warning: swap is nearly full ({swap_free // 1024} of {swap_total // 1024} MiB free); the host is "
              "already under memory pressure and guests may be slow", file=sys.stderr)
    cluster.up(only=only)
    for s in cluster.status():
        print(f"{s.name:10} {s.state}")
    return 0


def _init(args, directory: Path, lab_file: Path, keygen: Callable[[Path], None]) -> int:
    if lab_file.exists():
        print(f"lab already exists at {lab_file}; refusing to overwrite it", file=sys.stderr)
        return 2
    try:
        listed = json.loads(Path(args.artifacts).read_text())["artifacts"]
        artifacts = {key: listed[key]["path"] for key in ("kernel", "rootfs", "firecracker")}
    except (OSError, ValueError, KeyError) as error:
        print(f"cannot read kernel/rootfs/firecracker from {args.artifacts}: {error}", file=sys.stderr)
        return 2
    config = default_config(args.root, args.name)
    config.validate()
    directory.mkdir(mode=0o700, parents=True, exist_ok=True)
    if not (directory / "mgmt_key").exists():
        keygen(directory / "mgmt_key")
    config.save(lab_file)
    artifact_file = directory / "artifacts.json"
    artifact_file.write_text(json.dumps(artifacts, indent=2))
    artifact_file.chmod(0o600)
    print(f"lab {args.name} written to {directory}; start it with: python -m tests.e2e.lab --root {args.root} "
          f"--name {args.name} up")
    return 0
