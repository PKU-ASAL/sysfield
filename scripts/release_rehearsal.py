#!/usr/bin/env python3
"""Run a digest-pinned release/rollback rehearsal around an isolated instance.

The caller supplies the actual old/new/rollback commands because compose
projects and restore targets are deployment-specific. The script owns the
preflight, checksummed backup, phase ordering, and private evidence manifest.
It never deletes source state or prints environment contents.
"""
from __future__ import annotations

import argparse
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]


def image_id(image: str) -> str:
    result = subprocess.run(["docker", "image", "inspect", "--format", "{{.Id}}", image], text=True, capture_output=True)
    if result.returncode != 0 or not result.stdout.strip():
        raise RuntimeError(f"image is unavailable: {image}")
    value = result.stdout.strip()
    if not value.startswith("sha256:"):
        raise RuntimeError(f"image has no immutable id: {image}")
    return value


def run_phase(name: str, command: str) -> None:
    print(f"[release-rehearsal] {name}", flush=True)
    subprocess.run(["bash", "-o", "errexit", "-o", "nounset", "-o", "pipefail", "-c", command], check=True, cwd=ROOT)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--old-image", required=True)
    parser.add_argument("--new-image", required=True)
    parser.add_argument("--project", required=True)
    parser.add_argument("--env-file", type=Path, required=True)
    parser.add_argument("--backup", type=Path, required=True)
    parser.add_argument("--old-command", required=True, help="isolated old-release start/smoke command")
    parser.add_argument("--new-command", required=True, help="new-release upgrade/start/verify command")
    parser.add_argument("--rollback-command", required=True, help="restore backup and verify rollback command")
    args = parser.parse_args()
    if not args.env_file.is_file() or not args.env_file.is_absolute():
        raise SystemExit("--env-file must be an existing absolute path")
    if args.backup.exists():
        raise SystemExit("backup destination already exists; use a fresh isolated path")
    old_id, new_id = image_id(args.old_image), image_id(args.new_image)
    if old_id == new_id:
        raise SystemExit("old and new image ids must differ")
    backup_cmd = f"{sys.executable} scripts/state_migration.py backup --project {args.project!s} --env-file {args.env_file!s} --destination {args.backup!s}"
    run_phase("old release smoke", args.old_command)
    run_phase("checksummed backup", backup_cmd)
    run_phase("backup verification", f"{sys.executable} scripts/state_migration.py verify --source {args.backup!s}")
    run_phase("new release upgrade", args.new_command)
    run_phase("isolated rollback", args.rollback_command)
    evidence = args.backup / "release-rehearsal.json"
    payload = {"version": 1, "created_at": datetime.now(timezone.utc).isoformat(), "project": args.project,
               "old_image": args.old_image, "old_image_id": old_id, "new_image": args.new_image, "new_image_id": new_id,
               "phases": ["old release smoke", "checksummed backup", "backup verification", "new release upgrade", "isolated rollback"]}
    raw = json.dumps(payload, sort_keys=True, indent=2).encode()
    evidence.write_bytes(raw + b"\n")
    evidence.chmod(0o600)
    payload["evidence_sha256"] = hashlib.sha256(raw + b"\n").hexdigest()
    evidence.write_text(json.dumps(payload, sort_keys=True, indent=2) + "\n")
    print(f"[release-rehearsal] complete: {evidence}", flush=True)
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except (RuntimeError, subprocess.CalledProcessError) as error:
        raise SystemExit(str(error)) from error
