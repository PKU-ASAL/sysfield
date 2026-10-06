#!/usr/bin/env python3
"""Fail-closed preflight and launcher for the opt-in Firecracker E2E."""
from __future__ import annotations

import argparse
import os
from pathlib import Path
import stat
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
LIVE = ROOT / "vm-images/l1-firecracker-web/live_e2e.py"


def read_env_file(path: Path) -> dict[str, str]:
    values: dict[str, str] = {}
    for number, raw in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        key, sep, value = line.partition("=")
        if not sep or not key.replace("_", "").isalnum() or not key.isupper():
            raise ValueError(f"invalid VM env line {number}")
        values[key] = value.strip().strip("\"'")
    return values


def preflight(env: dict[str, str] | None = None) -> list[str]:
    env = os.environ if env is None else env
    if env.get("CYBERFIELD_VM_ENABLED") != "true":
        raise ValueError("CYBERFIELD_VM_ENABLED=true is required for VM E2E")
    for key in ("CYBERFIELD_VM_ROOT", "VM_VALIDATION_RUN_DIR", "SYSBOX_FIRECRACKER_BINARY", "SYSBOX_VM_ARTIFACT_DIR"):
        if not env.get(key):
            raise ValueError(f"{key} is required for VM E2E")
    binary = Path(env["SYSBOX_FIRECRACKER_BINARY"]).expanduser()
    if not binary.is_file() or not (binary.stat().st_mode & stat.S_IXUSR):
        raise ValueError("SYSBOX_FIRECRACKER_BINARY must be an executable file")
    artifacts = Path(env["SYSBOX_VM_ARTIFACT_DIR"]).expanduser()
    if not artifacts.is_dir():
        raise ValueError("SYSBOX_VM_ARTIFACT_DIR must be an existing directory")
    if not (artifacts / "l1-firecracker-web.ext4").is_file():
        raise ValueError("Firecracker rootfs artifact l1-firecracker-web.ext4 is missing")
    if not LIVE.is_file():
        raise ValueError("Firecracker live E2E script is missing")
    Path(env["VM_VALIDATION_RUN_DIR"]).expanduser().mkdir(parents=True, exist_ok=True, mode=0o700)
    return [str(LIVE)]


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--preflight", action="store_true")
    parser.add_argument("--env-file", type=Path)
    parser.add_argument("args", nargs=argparse.REMAINDER)
    ns = parser.parse_args()
    try:
        env = dict(os.environ)
        env["PYTHONDONTWRITEBYTECODE"] = "1"
        if ns.env_file:
            env.update(read_env_file(ns.env_file))
        command = preflight(env)
        if ns.preflight:
            print("VM E2E preflight passed")
            return 0
        result = subprocess.run([sys.executable, *command, *ns.args], cwd=ROOT, env=env, check=False)
        return result.returncode
    except (OSError, ValueError) as error:
        print(str(error), file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
