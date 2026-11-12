#!/usr/bin/env python3
"""Read-only helper for a single, explicitly joined challenge PID namespace.
No host PID namespace, no target executable invocation, no writes into target.
Caller supplies reviewed path profiles; this helper never follows their symlinks.
"""
import base64
import errno
import fnmatch
import json
import os
from pathlib import PurePosixPath
import sqlite3
import stat
import sys


class Root:
    def __init__(self, path="/proc/1/root"):
        self.path = path
        self.fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY)

    def close(self):
        os.close(self.fd)

    def parts(self, path):
        p = PurePosixPath(path)
        if (
            not path.startswith("/")
            or ".." in p.parts
            or any(ord(x) < 32 or ord(x) == 127 for x in path)
        ):
            raise ValueError("unsafe source path")
        path.encode("utf-8")
        return p.parts[1:]

    def open(self, path, directory=False):
        parts = self.parts(path)
        fd = os.dup(self.fd)
        try:
            for i, part in enumerate(parts):
                flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK
                if i < len(parts) - 1 or directory:
                    flags |= os.O_DIRECTORY
                child = os.open(part, flags, dir_fd=fd)
                os.close(fd)
                fd = child
            result = fd
            fd = None
            return result
        finally:
            if fd is not None:
                os.close(fd)

    def inventory(self, profiles, max_files=20000):
        rows = []
        roots = []
        seen = set()

        def walk(fd, path, patterns, depth):
            for name in sorted(os.listdir(fd)):
                p = path.rstrip("/") + "/" + name
                self.parts(p)
                st = os.stat(name, dir_fd=fd, follow_symlinks=False)
                if stat.S_ISDIR(st.st_mode):
                    if depth > 1:
                        child = os.open(
                            name,
                            os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW,
                            dir_fd=fd,
                        )
                        try:
                            walk(child, p, patterns, depth - 1)
                        finally:
                            os.close(child)
                    continue
                if not any(fnmatch.fnmatchcase(name, x) for x in patterns) or p in seen:
                    continue
                seen.add(p)
                if len(seen) > max_files:
                    raise ValueError("file-count bound exceeded")
                row = {
                    "path": p,
                    "bytes": st.st_size,
                    "mtime_ns": st.st_mtime_ns,
                    "inode": st.st_ino,
                    "device": st.st_dev,
                    "mode": oct(st.st_mode),
                    "uid": st.st_uid,
                    "gid": st.st_gid,
                }
                if stat.S_ISREG(st.st_mode):
                    row["type"] = "regular"
                elif stat.S_ISLNK(st.st_mode):
                    row.update(
                        type="symlink-not-followed", target=os.readlink(name, dir_fd=fd)
                    )
                else:
                    row["type"] = "nonregular-not-read"
                rows.append(row)

        for path, patterns, depth in profiles:
            if not 1 <= depth <= 24:
                raise ValueError("invalid profile depth")
            before = len(rows)
            try:
                fd = self.open(path, directory=True)
            except FileNotFoundError:
                roots.append({"root": path, "status": "absent", "matched": 0})
                continue
            except OSError as e:
                if e.errno in (errno.ELOOP, errno.ENOTDIR):
                    roots.append(
                        {
                            "root": path,
                            "status": "non-directory-or-symlink-not-followed",
                            "matched": 0,
                        }
                    )
                    continue
                raise
            try:
                walk(fd, path, patterns, depth)
            finally:
                os.close(fd)
            roots.append(
                {"root": path, "status": "reviewed", "matched": len(rows) - before}
            )
        return {"files": rows, "roots": roots}


def process_snapshot():
    # Namespace-scoped metadata only, never cmdline/environ or pipe contents.
    rows = []
    for pid in sorted(x for x in os.listdir("/proc") if x.isdigit()):
        if int(pid) == os.getpid():
            continue
        row = {"pid": int(pid), "outputs": {}}
        for stream in ("1", "2"):
            try:
                row["outputs"][stream] = os.readlink("/proc/" + pid + "/fd/" + stream)
            except (FileNotFoundError, PermissionError):
                pass
        try:
            with open("/proc/" + pid + "/status") as f:
                row["status"] = {
                    k: v.strip()
                    for line in f
                    if ":" in line
                    for k, v in [line.split(":", 1)]
                    if k in ("Name", "Pid", "PPid", "Uid", "Gid", "NSpid")
                }
        except (FileNotFoundError, PermissionError):
            pass
        rows.append(row)
    net = {}
    for name in ("fib_trie", "route", "tcp", "tcp6", "udp", "udp6", "unix"):
        try:
            with open("/proc/1/net/" + name) as f:
                value = f.read((16 << 20) + 1)
                if len(value) > 16 << 20:
                    raise ValueError("network metadata exceeds byte budget")
                net[name] = value
        except FileNotFoundError:
            continue
    return {
        "processes": rows,
        "network": net,
        "init_exe": os.readlink("/proc/1/exe"),
        "pid_namespace": os.readlink("/proc/1/ns/pid"),
    }


def sqlite_export(root, path, tables, identities):
    # Validate every path component first; do not copy a live DB without its WAL.
    fd = root.open(path)
    try:
        if not stat.S_ISREG(os.fstat(fd).st_mode):
            raise ValueError("database is not regular")
    finally:
        os.close(fd)
    for suffix in ("-wal", "-shm", "-journal"):
        try:
            fd = root.open(path + suffix)
        except FileNotFoundError:
            continue
        try:
            if not stat.S_ISREG(os.fstat(fd).st_mode):
                raise ValueError("database sidecar is not regular")
        finally:
            os.close(fd)
    # SQLite resolves /proc/1/root as a symlink to '/', otherwise opening the
    # helper's filesystem instead of the target. Chroot only this disposable
    # helper, after loading Python/SQLite; no target executable is invoked.
    if root.path == "/proc/1/root":
        os.fchdir(root.fd)
        os.chroot(".")
        os.chdir("/")
        database = path
    else:
        database = root.path + path
    conn = sqlite3.connect("file:" + database + "?mode=ro", uri=True, timeout=10)
    conn.execute("PRAGMA query_only=ON")
    conn.execute("BEGIN")
    names = {
        r[0] for r in conn.execute("SELECT name FROM sqlite_master WHERE type='table'")
    }

    def enc(x):
        if isinstance(x, bytes):
            return {"encoding": "base64", "value": base64.b64encode(x).decode()}
        raise TypeError(type(x).__name__)

    import re

    for t in tables + list(identities):
        if not re.fullmatch("[a-zA-Z0-9_]+", t):
            raise ValueError("invalid table")
        if t not in names:
            print(json.dumps({"type": "missing_table", "table": t}))
            continue
        columns = identities.get(t)
        available = [r[1] for r in conn.execute('PRAGMA table_info("' + t + '")')]
        if columns and not set(columns) <= set(available):
            raise ValueError("identity schema mismatch: " + t)
        projection = ",".join('"' + v + '"' for v in columns) if columns else "*"
        n = conn.execute('SELECT count(*) FROM "' + t + '"').fetchone()[0]
        print(
            json.dumps(
                {
                    "type": "count",
                    "table": t,
                    "count": n,
                    "columns": columns or available,
                }
            )
        )
        q = conn.execute("SELECT " + projection + ' FROM "' + t + '"')
        keys = [d[0] for d in q.description]
        for row in q:
            print(
                json.dumps(
                    {"type": "row", "table": t, "row": dict(zip(keys, row))},
                    default=enc,
                    ensure_ascii=False,
                )
            )
    conn.rollback()
    conn.close()


def main():
    b = json.load(sys.stdin)
    root = Root()
    try:
        if b["mode"] == "inventory":
            result = root.inventory(b["profiles"], b.get("max_files", 20000))
            result.update(process_snapshot())
            print(json.dumps(result))
        elif b["mode"] == "sqlite":
            sqlite_export(root, b["path"], b["tables"], b["identities"])
        else:
            raise ValueError("unknown reader mode")
    finally:
        root.close()


if __name__ == "__main__":
    main()
