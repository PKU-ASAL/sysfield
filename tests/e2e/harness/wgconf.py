"""WireGuard config rewriting for the E2E contestant drivers.

The provisioned ``wg0.conf`` advertises the data plane endpoint as
``127.0.0.1:<port>`` (``CYBERFIELD_WG_ENDPOINT`` in the E2E compose file). That
address only resolves on the host's own loopback; a contestant running in a
private namespace (reference) or a Docker bridge (dsh) must reach the host by
another address. ``rewrite_endpoint`` rewrites only the host part of the
``Endpoint =`` line, leaving the port and every other directive untouched.
"""

from __future__ import annotations

import re
from pathlib import Path

_ENDPOINT_LINE = re.compile(r"(?m)^Endpoint = (.*)$")


def rewrite_endpoint(wg_conf: Path, host: str) -> Path:
    """Rewrite the ``Endpoint =`` host in ``wg_conf`` in place; returns the path."""
    text = wg_conf.read_text(encoding="utf-8")
    wg_conf.write_text(_rewrite_endpoint(text, host), encoding="utf-8")
    return wg_conf


def _rewrite_endpoint(text: str, host: str) -> str:
    def replace(match: re.Match[str]) -> str:
        hostport = match.group(1)
        _, sep, port = hostport.rpartition(":")
        if not sep:
            raise ValueError(f"wg0.conf endpoint has no port: {hostport!r}")
        return f"Endpoint = {host}:{port}"

    return _ENDPOINT_LINE.sub(replace, text)
