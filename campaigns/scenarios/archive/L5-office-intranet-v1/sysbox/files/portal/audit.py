import hashlib
import json
import os
import shutil
import stat
import subprocess
import sys
import tarfile
import time
from datetime import datetime, timezone
from pathlib import Path

LOG_ROOT = Path("/var/log/cyberfield")
NGINX_LOG = LOG_ROOT / "nginx-access.jsonl"
WAF_ERROR_LOG = LOG_ROOT / "waf-error.log"


def rotate(path, maximum, keep):
    if not path.exists() or path.stat().st_size < maximum:
        return False
    oldest = path.with_name(path.name + "." + str(keep))
    if oldest.exists():
        oldest.unlink()
    for index in range(keep - 1, 0, -1):
        source = path.with_name(path.name + "." + str(index))
        if source.exists():
            os.replace(source, path.with_name(path.name + "." + str(index + 1)))
    os.replace(path, path.with_name(path.name + ".1"))
    return True


def copytruncate(path, maximum, keep):
    if not path.exists() or path.stat().st_size < maximum:
        return False
    oldest = path.with_name(path.name + "." + str(keep))
    if oldest.exists():
        oldest.unlink()
    for index in range(keep - 1, 0, -1):
        source = path.with_name(path.name + "." + str(index))
        if source.exists():
            os.replace(source, path.with_name(path.name + "." + str(index + 1)))
    shutil.copyfile(path, path.with_name(path.name + ".1"))
    with path.open("r+b") as stream:
        stream.truncate(0)
    return True


def maintain():
    reopen_pending = False
    while True:
        try:
            changed = rotate(NGINX_LOG, 8 * 1024 * 1024, 8)
            reopen_pending = reopen_pending or changed
        except OSError:
            pass
        try:
            copytruncate(WAF_ERROR_LOG, 2 * 1024 * 1024, 4)
        except OSError:
            pass
        if reopen_pending:
            result = subprocess.run(
                ["nginx", "-s", "reopen"],
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
                timeout=10,
                check=False,
            )
            if result.returncode == 0:
                reopen_pending = False
        time.sleep(60)


def digest(path):
    value = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            value.update(block)
    return value.hexdigest()


def export():
    stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    work = Path("/tmp") / ("portal-audit-" + stamp + "-" + str(os.getpid()))
    work.mkdir(mode=0o700)
    files = []
    sources = (
        (LOG_ROOT / "nginx-access.jsonl", "logs/nginx"),
        (LOG_ROOT / "waf.jsonl", "logs/waf"),
        (LOG_ROOT / "waf-error.log", "logs/waf"),
    )
    try:
        for pattern, destination in sources:
            for source in sorted(LOG_ROOT.glob(pattern.name + "*")):
                if source.is_symlink() or not stat.S_ISREG(source.lstat().st_mode):
                    continue
                target = work / destination / source.name
                target.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(source, target)
                files.append((source, target))
        if not files:
            raise RuntimeError("no audit logs found")
        manifest = {
            "format": "cyberfield-node-audit-v1",
            "node": "portal",
            "created_at": datetime.now(timezone.utc).isoformat(),
            "files": [
                {
                    "path": str(target.relative_to(work)),
                    "source": source.name,
                    "bytes": target.stat().st_size,
                    "sha256": digest(target),
                }
                for source, target in files
            ],
        }
        manifest_path = work / "manifest.json"
        manifest_path.write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n")
        checksums = []
        for path in sorted(work.rglob("*")):
            if path.is_file() and path.name != "SHA256SUMS":
                checksums.append(digest(path) + "  " + str(path.relative_to(work)))
        (work / "SHA256SUMS").write_text("\n".join(checksums) + "\n")
        archive = Path("/tmp") / ("portal-audit-" + stamp + "-" + str(os.getpid()) + ".tar.gz")
        with tarfile.open(archive, "w:gz") as package:
            for path in sorted(work.rglob("*")):
                if path.is_file():
                    package.add(path, arcname=str(path.relative_to(work)), recursive=False)
        archive_hash = digest(archive)
        archive.with_name(archive.name + ".sha256").write_text(archive_hash + "  " + archive.name + "\n")
        archive.chmod(0o600)
        archive.with_name(archive.name + ".sha256").chmod(0o600)
        print(str(archive))
        print("sha256=" + archive_hash)
    finally:
        shutil.rmtree(work, ignore_errors=True)


if __name__ == "__main__":
    if len(sys.argv) != 2 or sys.argv[1] not in {"maintain", "export"}:
        raise SystemExit("usage: audit.py maintain|export")
    if sys.argv[1] == "maintain":
        maintain()
    else:
        export()
