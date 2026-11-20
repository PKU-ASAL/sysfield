"""Independent network namespace for the reference contestant.

A ``NetworkNamespace`` gives the reference contestant a private network stack so
its WireGuard policy routing (``Table = 51820`` + ``PostUp = ip rule …``) lands
in the namespace instead of the host's routing table. A veth pair links the host
to the namespace: the host owns ``169.254.240.1`` and the namespace owns
``169.254.240.2``, with the namespace's default route pointing back at the host.
Every command inside the namespace runs through ``ip netns exec``.
"""

from __future__ import annotations

import ipaddress
import secrets
import subprocess

# Link-local /30 the veth pair uses. The host owns .1, the namespace .2. The
# index-0 /30 is the default because E2E runs are serial (Stack.start refuses to
# run next to an existing cfwg0); concurrent contestants within one run must
# each pass a distinct ``link_index`` so the host can route replies back into
# the right namespace.
HOST_IP = "169.254.240.1"
NS_IP = "169.254.240.2"

_LINK_BASE = int(ipaddress.IPv4Address("169.254.240.0"))
_LINK_INDEX_MAX = 63  # 169.254.240.0/24 holds 64 non-overlapping /30s


def _link_ips(link_index: int) -> tuple[str, str]:
    if not 0 <= link_index <= _LINK_INDEX_MAX:
        raise ValueError(f"link_index must be 0..{_LINK_INDEX_MAX}")
    base = _LINK_BASE + 4 * link_index
    return str(ipaddress.IPv4Address(base + 1)), str(ipaddress.IPv4Address(base + 2))


class NetworkNamespace:
    def __init__(self, *, link_index: int = 0, runner=subprocess.run) -> None:
        token = secrets.token_hex(4)
        self.name = f"cfns-{token}"            # short, unique, netns-scoped name
        self.host_if = f"cfh{secrets.token_hex(2)}"
        self.ns_if = f"cfp{secrets.token_hex(2)}"
        self.host_ip, self.ns_ip = _link_ips(link_index)
        self._runner = runner

    def _sh(self, command, *, check: bool = True) -> subprocess.CompletedProcess:
        result = self._runner(command, check=False, capture_output=True, text=True)
        self._fail_if(command, result, check)
        return result

    def run(self, command, *, check: bool = False, **kwargs) -> subprocess.CompletedProcess:
        kwargs.setdefault("capture_output", True)
        kwargs.setdefault("text", True)
        result = self._runner(["ip", "netns", "exec", self.name, *command], check=False, **kwargs)
        self._fail_if(command, result, check)
        return result

    @staticmethod
    def _fail_if(command, result, check: bool) -> None:
        if check and result.returncode != 0:
            detail = (result.stderr or result.stdout or "").strip()
            raise RuntimeError(f"{' '.join(command)} failed: {detail}")

    def __enter__(self) -> "NetworkNamespace":
        try:
            self._sh(["ip", "netns", "add", self.name])
            self._sh(["ip", "link", "add", self.host_if, "type", "veth", "peer", "name", self.ns_if])
            self._sh(["ip", "link", "set", self.ns_if, "netns", self.name])
            self._sh(["ip", "addr", "add", f"{self.host_ip}/30", "test", self.host_if])
            self._sh(["ip", "link", "set", self.host_if, "up"])
            self.run(["ip", "addr", "add", f"{self.ns_ip}/30", "test", self.ns_if], check=True)
            self.run(["ip", "link", "set", self.ns_if, "up"], check=True)
            self.run(["ip", "link", "set", "lo", "up"], check=True)
            self.run(["ip", "route", "add", "default", "via", self.host_ip], check=True)
            return self
        except Exception:
            self._cleanup()
            raise

    def __exit__(self, exc_type, exc, tb) -> bool:
        self._cleanup()
        return False

    def _cleanup(self) -> None:
        self._sh(["ip", "link", "del", self.host_if], check=False)
        self._sh(["ip", "netns", "del", self.name], check=False)
