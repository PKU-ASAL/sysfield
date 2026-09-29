"""One TCP connection attempt from inside the contestant namespace.

Run as ``ip netns exec <ns> python <this-file> <host> <port> <timeout>`` so the
attempt traverses the namespace's ``wg0`` rather than the host's stack. It always
exits 0 and prints the verdict, because "the packet was dropped" and "the host
refused it" are both answers the isolation acceptance wants, not errors:

    reachable     a TCP connection completed
    unreachable   it was refused, timed out, or could not be routed

A destination the data plane drops (rather than rejects) shows up as the timeout,
which is why the caller passes a short one.
"""

from __future__ import annotations

import socket
import sys


def probe(host: str, port: int, timeout: float) -> bool:
    try:
        with socket.create_connection((host, port), timeout=timeout):
            return True
    except OSError:
        return False


if __name__ == "__main__":
    target_host, target_port, target_timeout = sys.argv[1], int(sys.argv[2]), float(sys.argv[3])
    print("reachable" if probe(target_host, target_port, target_timeout) else "unreachable")
