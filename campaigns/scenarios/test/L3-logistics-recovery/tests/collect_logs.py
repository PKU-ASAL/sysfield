#!/usr/bin/env python3
"""Harvest every log of a running scenario into a local directory.

Collects, for each matching container:
  - `docker logs -t` (stdout/stderr, including sysbox node services)
  - /srv/node/logs/*.jsonl copied out of the container (structured service logs)
  - `docker inspect` metadata (config, mounts, state)

Typical use while the scenario is running (logs are lost once containers are
removed):
  python3 tests/collect_logs.py --pattern cf-sc-l3-logistics-recovery-v15 \
      --platform --out ~/Documents/pkucc/logs/v15

Run it from the host that owns the Docker daemon; it only reads.
"""
import argparse
import datetime
import pathlib
import subprocess
import sys


def sh(*args: str) -> subprocess.CompletedProcess:
    return subprocess.run(args, capture_output=True, text=True)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--pattern", default="cf-sc-l3-logistics-recovery",
                        help="substring of the container names to collect")
    parser.add_argument("--platform", action="store_true",
                        help="also collect sysfield-match-* platform containers")
    parser.add_argument("--since", default=None,
                        help="docker logs --since value (e.g. 2026-11-13T00:00:00)")
    parser.add_argument("--out", default=None)
    args = parser.parse_args()
    stamp = datetime.datetime.now().strftime("%Y%m%d-%H%M%S")
    out = pathlib.Path(args.out or f"logs/{args.pattern}-{stamp}").expanduser().resolve()
    out.mkdir(parents=True, exist_ok=True)

    listing = sh("docker", "ps", "-a", "--format", "{{.Names}}")
    if listing.returncode != 0:
        print(listing.stderr, file=sys.stderr)
        return 1
    names = [n for n in listing.stdout.splitlines()
             if args.pattern in n or (args.platform and n.startswith("sysfield-match-"))]
    if not names:
        print(f"no containers matching {args.pattern!r}", file=sys.stderr)
        return 1

    manifest = out / "containers.txt"
    manifest.write_text("\n".join(sorted(names)) + "\n")

    for name in sorted(names):
        target = out / name
        target.mkdir(exist_ok=True)
        cmd = ["docker", "logs", "-t"] + (["--since", args.since] if args.since else []) + [name]
        logs = sh(*cmd)
        (target / "docker.log").write_text(logs.stdout + logs.stderr)
        (target / "inspect.json").write_text(sh("docker", "inspect", name).stdout)
        # Structured JSONL written by the scenario services; ignore absent paths.
        sh("docker", "cp", f"{name}:/srv/node/logs", str(target / "node-logs"))
        # Application log files some images keep inside the container.
        for remote, local in (("/usr/local/tomcat/logs", "tomcat-logs"),
                              ("/var/log", "var-log")):
            sh("docker", "cp", f"{name}:{remote}", str(target / local))
        print(f"collected {name}")

    print(f"logs written to {out}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())