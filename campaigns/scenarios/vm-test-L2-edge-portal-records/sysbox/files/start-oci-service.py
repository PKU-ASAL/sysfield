#!/usr/bin/env python3
"""Start an original OCI image service detached from Sysbox's vsock exec."""

import os
from pathlib import Path
import re
import socket
import subprocess
import sys
import time


if len(sys.argv) < 4:
    raise SystemExit("usage: start-oci-service.py NAME PORT PROGRAM [ARGS...]")
name, port, *command = sys.argv[1:]
if not re.fullmatch(r"[a-z0-9-]+", name):
    raise SystemExit("invalid service name")
port = int(port)
root = Path("/opt/cyberfield/oci-root")
log = Path("/opt/cyberfield") / f"{name}-service.log"
with open(os.devnull, "rb") as stdin, log.open("ab") as output:
    child = subprocess.Popen(
        ["/usr/sbin/chroot", str(root), *command],
        stdin=stdin, stdout=output, stderr=output,
        env=os.environ.copy(), start_new_session=True, close_fds=True,
    )

deadline = time.monotonic() + 15
while time.monotonic() < deadline:
    if child.poll() is not None:
        detail = log.read_text(errors="replace")[-2000:]
        raise SystemExit(f"{name} exited with status {child.returncode}: {detail}")
    try:
        with socket.create_connection(("127.0.0.1", port), timeout=1):
            print(f"{name} listening", flush=True)
            raise SystemExit(0)
    except OSError:
        time.sleep(0.2)
raise SystemExit(f"{name} did not listen on {port} within 15 seconds")
