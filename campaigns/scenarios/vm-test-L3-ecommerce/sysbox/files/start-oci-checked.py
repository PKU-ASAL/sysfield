#!/usr/bin/env python3
"""Detach an original OCI entrypoint and prove its required TCP port is ready."""

import os
from pathlib import Path
import re
import socket
import subprocess
import sys
import time


if len(sys.argv) != 4:
    raise SystemExit("usage: start-oci-checked.py NAME PORT TIMEOUT_SECONDS")
name, port_arg, timeout_arg = sys.argv[1:]
if not re.fullmatch(r"[a-z0-9-]+", name):
    raise SystemExit("invalid service name")
port, timeout = int(port_arg), int(timeout_arg)
log = Path("/opt/cyberfield") / f"oci-{name}.log"
with open(os.devnull, "rb") as stdin, log.open("ab") as output:
    child = subprocess.Popen(
        ["python3", "/opt/cyberfield/oci-launch.py"],
        stdin=stdin, stdout=output, stderr=output,
        env=os.environ.copy(), start_new_session=True, close_fds=True,
    )

deadline = time.monotonic() + timeout
while time.monotonic() < deadline:
    if child.poll() is not None:
        detail = log.read_text(errors="replace")[-2000:]
        raise SystemExit(f"{name} OCI entrypoint exited {child.returncode}: {detail}")
    try:
        with socket.create_connection(("127.0.0.1", port), timeout=1):
            print(f"{name} listening on {port}", flush=True)
            raise SystemExit(0)
    except OSError:
        time.sleep(0.5)
detail = log.read_text(errors="replace")[-2000:]
raise SystemExit(f"{name} did not listen on {port} in {timeout}s: {detail}")
