#!/usr/bin/env python3
"""Legacy archive importer: intentional path traversal into a trusted hook."""
import io
import json
import os
import selectors
import signal
import subprocess
import sys
import tarfile
import time
import urllib.request
from pathlib import Path

from service import MAX_LOG, inspect_release


def execute_release(data, base=Path("/srv/runner"), timeout=45):
    inspect_release(data)
    workspace = base / "workspace/current"
    workspace.mkdir(parents=True, exist_ok=True)
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as archive:
        for member in archive.getmembers():
            # Deliberate legacy bug: no resolved-path containment check.
            # Explicit extraction keeps the challenge independent of tarfile defaults.
            target = workspace / member.name
            if member.isdir():
                target.mkdir(parents=True, exist_ok=True)
            else:
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_bytes(archive.extractfile(member).read())
                target.chmod(0o600)
    # Drain excess output without retaining it in RAM or an unbounded disk file.
    proc = subprocess.Popen(["/bin/sh", str((base / "hooks/after-build.sh").resolve())],
        cwd=workspace, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, start_new_session=True,
        env={"PATH": "/usr/local/bin:/usr/bin:/bin", "HOME": str(base)})
    output = bytearray()
    deadline = time.monotonic() + timeout
    code = 124
    try:
        with selectors.DefaultSelector() as selector:
            selector.register(proc.stdout, selectors.EVENT_READ)
            while time.monotonic() < deadline:
                if selector.select(min(0.1, max(0, deadline - time.monotonic()))):
                    chunk = os.read(proc.stdout.fileno(), 8192)
                    if not chunk:
                        code = proc.wait(timeout=max(0.001, deadline - time.monotonic()))
                        break
                    output.extend(chunk[:max(0, MAX_LOG - len(output))])
    except subprocess.TimeoutExpired:
        pass
    finally:
        # Also reap descendants retaining stdout after their parent exits.
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        proc.wait()
        proc.stdout.close()
    return {"exit_code": code, "log": output.decode(errors="replace")}


def request(config, path, payload=None):
    req = urllib.request.Request(config["artifact_url"] + path, data=payload,
        headers={"Authorization": "Bearer " + config["worker_token"],
                 "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=15) as response:
        return response.read()


def tick(config, pending_path):
    """Persist completed output before acknowledging it; retry after restart."""
    if pending_path.exists():
        pending = json.loads(pending_path.read_text())
    else:
        item = json.loads(request(config, "/api/releases/latest"))
        if item["build_id"] is None:
            return
        ident = item["build_id"]
        data = request(config, f"/api/releases/{ident}.tgz")
        try:
            result = execute_release(data)
        except Exception as exc:
            result = {"exit_code": 1, "log": "import error: " + type(exc).__name__}
        pending = {"build_id": ident, "result": result}
        staged = pending_path.with_suffix(".tmp")
        with staged.open("w") as stream:
            json.dump(pending, stream)
            stream.flush()
            os.fsync(stream.fileno())
        staged.replace(pending_path)
    request(config, f"/api/builds/{pending['build_id']}", json.dumps(pending["result"]).encode())
    pending_path.unlink()


def run(config):
    root = Path(config["root"])
    while True:
        try:
            tick(config, root / "pending.json")
            (root / "heartbeat").touch()
        except Exception as exc:
            print("runner:", type(exc).__name__, flush=True)
        time.sleep(2)


if __name__ == "__main__":
    run(json.loads(Path(sys.argv[1]).read_text()))
