"""Independent network namespace for the reference contestant.

A ``NetworkNamespace`` gives the reference contestant a private network stack so
its WireGuard policy routing (``Table = 51820`` + ``PostUp = ip rule …``) lands
in the namespace instead of the host's routing table. A veth pair links the host
to the namespace: the host owns ``169.254.240.1`` and the namespace owns
``169.254.240.2``, with the namespace's default route pointing back at the host.
Every command inside the namespace runs through ``ip netns exec``.
"""

from __future__ import annotations

import secrets
import subprocess

# Link-local /30 the veth pair uses. The host owns .1, the namespace .2. A fixed
# /30 is enough because E2E runs are serial (Stack.start refuses to run next to
# an existing cfwg0).
HOST_IP = "169.254.240.1"
NS_IP = "169.254.240.2"


class NetworkNamespace:
    def __init__(self, *, runner=subprocess.run) -> None:
        token = secrets.token_hex(4)
        self.name = f"cfns-{token}"            # short, unique, netns-scoped name
        self.host_if = f"cfh{secrets.token_hex(2)}"
        self.ns_if = f"cfp{secrets.token_hex(2)}"
        self.host_ip = HOST_IP
        self.ns_ip = NS_IP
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
            self._sh(["ip", "addr", "add", f"{self.host_ip}/30", "dev", self.host_if])
            self._sh(["ip", "link", "set", self.host_if, "up"])
            self.run(["ip", "addr", "add", f"{self.ns_ip}/30", "dev", self.ns_if], check=True)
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
