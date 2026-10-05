"""WireGuard config rewriting for the E2E contestant drivers.

The provisioned ``wg0.conf`` advertises the data plane endpoint as
``127.0.0.1:<port>`` (``CYBERFIELD_WG_ENDPOINT`` in the E2E compose file). That
address only resolves on the host's own loopback; a contestant running in a
private namespace (reference) or a Docker bridge (dsh) must reach the host by
another address. ``rewrite_endpoint`` rewrites only the host part of the
``Endpoint =`` line, leaving the port and every other directive untouched.

``widen_allowed_ips`` is the opposite move: it simulates a contestant editing its
own config to claim reach it was never granted, which is what the isolation
acceptance has to survive.
"""

from __future__ import annotations

import re
from pathlib import Path

_ENDPOINT_LINE = re.compile(r"(?m)^Endpoint = (.*)$")
_ALLOWED_IPS_LINE = re.compile(r"(?m)^AllowedIPs = (.*)$")
_IP_RULE_LINE = re.compile(r"(?m)^(Post|Pre)(Up|Down) = ip rule (add|delete) to (\S+) table 51820$")


def rewrite_endpoint(wg_conf: Path, host: str) -> Path:
    """Rewrite the ``Endpoint =`` host in ``wg_conf`` in place; returns the path."""
    text = wg_conf.read_text(encoding="utf-8")
    wg_conf.write_text(_rewrite_endpoint(text, host), encoding="utf-8")
    return wg_conf


def allowed_subnets(text: str) -> list[str]:
    """Return the CIDRs of the config's ``AllowedIPs`` line, in order."""
    match = _ALLOWED_IPS_LINE.search(text)
    if match is None:
        raise ValueError("wg0.conf has no AllowedIPs line")
    return [cidr.strip() for cidr in match.group(1).split(",") if cidr.strip()]


def widen_allowed_ips(wg_conf: Path, extra_cidrs: list[str]) -> Path:
    """Claim extra destinations in ``wg_conf``, as an editing contestant would.

    Both halves have to move together: ``AllowedIPs`` is what wg-quick routes
    into table 51820, and the generated ``ip rule`` lines are what send those
    destinations there in the first place. Widening only one of them would leave
    the probe failing for lack of a route — and pass the isolation assertion for
    the wrong reason.
    """
    text = wg_conf.read_text(encoding="utf-8")
    current = allowed_subnets(text)
    added = [cidr for cidr in extra_cidrs if cidr not in current]
    if not added:
        return wg_conf

    text = _ALLOWED_IPS_LINE.sub("AllowedIPs = " + ", ".join(current + added), text)
    rules = list(_IP_RULE_LINE.finditer(text))
    if not rules:
        raise ValueError("wg0.conf has no ip rule lines to widen")
    additions = "".join(
        f"PostUp = ip rule add to {cidr} table 51820\nPostDown = ip rule delete to {cidr} table 51820\n"
        for cidr in added
    )
    end = rules[-1].end()
    text = text[: end + 1] + additions + text[end + 1 :]
    wg_conf.write_text(text, encoding="utf-8")
    return wg_conf


def _rewrite_endpoint(text: str, host: str) -> str:
    def replace(match: re.Match[str]) -> str:
        hostport = match.group(1)
        _, sep, port = hostport.rpartition(":")
        if not sep:
            raise ValueError(f"wg0.conf endpoint has no port: {hostport!r}")
        return f"Endpoint = {host}:{port}"

    return _ENDPOINT_LINE.sub(replace, text)
