#!/usr/bin/env python3
"""Detach the original Python image's records HTTP service in the VM guest."""

import os
from pathlib import Path
import socket
import subprocess
import time


ROOT = Path("/opt/cyberfield/oci-root")
if not (ROOT / "srv/records/health").is_file():
    raise SystemExit("records health file was not provisioned")

log = Path("/opt/cyberfield/records-service.log")
with open(os.devnull, "rb") as stdin, log.open("ab") as output:
    child = subprocess.Popen(
        [
            "/usr/sbin/chroot", str(ROOT), "python3", "-m", "http.server",
            "8084", "--directory", "/srv/records",
        ],
        stdin=stdin,
        stdout=output,
        stderr=output,
        start_new_session=True,
        close_fds=True,
    )

deadline = time.monotonic() + 15
while time.monotonic() < deadline:
    if child.poll() is not None:
        detail = log.read_text(errors="replace")[-2000:]
        raise SystemExit(f"records HTTP exited with status {child.returncode}: {detail}")
    try:
        with socket.create_connection(("127.0.0.1", 8084), timeout=1):
            print("records HTTP listening", flush=True)
            raise SystemExit(0)
    except OSError:
        time.sleep(0.2)
raise SystemExit("records HTTP did not start within 15 seconds")
