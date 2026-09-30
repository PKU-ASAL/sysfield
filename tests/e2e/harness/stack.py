from __future__ import annotations

import os
import secrets
import shutil
import socket
import subprocess
import time
import urllib.error
import urllib.request
from dataclasses import dataclass
from pathlib import Path


ROOT = Path(__file__).resolve().parents[3]
COMPOSE_FILE = ROOT / "tests" / "e2e" / "compose.yaml"
_CLAIMED_PORTS: set[int] = set()

# The dsh contestant runs on a dedicated Docker network whose subnet matches the
# cyberfield-wg dshCIDR (see cmd/cyberfield-wg/main.go), so the data plane's
# source-IP isolation rules for the untrusted dsh container actually match.
DSH_NETWORK = "cyberfield-dsh"
DSH_SUBNET = "172.30.252.0/24"


def check_wireguard_prerequisites() -> None:
    if shutil.which("wg-quick") is None:
        raise RuntimeError("e2e-allinone requires wg-quick on the host")
    if shutil.which("ip") is None:
        raise RuntimeError("e2e-allinone requires ip on the host")
    if not Path("/dev/net/tun").exists():
        raise RuntimeError("e2e-allinone requires /dev/net/tun")
    if os.geteuid() != 0:
        raise RuntimeError("e2e-allinone must run as root with CAP_NET_ADMIN")
    _check_netns_capability()


def _check_netns_capability() -> None:
    """Probe CAP_NET_ADMIN by creating and deleting a throwaway network namespace."""
    name = f"cfprobe-{secrets.token_hex(4)}"
    add = subprocess.run(["ip", "netns", "add", name], check=False, capture_output=True, text=True)
    if add.returncode != 0:
        raise RuntimeError("e2e-allinone requires ip netns and CAP_NET_ADMIN")
    subprocess.run(["ip", "netns", "del", name], check=False, capture_output=True, text=True)


def _free_port() -> int:
    while True:
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = int(sock.getsockname()[1])
        if port not in _CLAIMED_PORTS:
            _CLAIMED_PORTS.add(port)
            return port


@dataclass(frozen=True)
class Endpoints:
    web: str
    sysbox: str
    postgres_port: int


@dataclass
class Stack:
    artifact_dir: Path
    project: str
    ports: dict[str, int]
    master_key: str
    control_token: str

    @classmethod
    def create(cls, artifact_dir: Path) -> "Stack":
        ports = {name: _free_port() for name in ("web", "idp", "sysbox", "wg_control", "wg_data", "postgres")}
        return cls(
            artifact_dir=artifact_dir.resolve(),
            project=f"cyberfield-e2e-{secrets.token_hex(5)}",
            ports=ports,
            master_key=secrets.token_hex(32),
            control_token=secrets.token_hex(32),
        )

    def environment(self) -> dict[str, str]:
        env = os.environ.copy()
        env.update(
            {
                "COMPOSE_PROJECT_NAME": self.project,
                "E2E_ARTIFACT_DIR": str(self.artifact_dir),
                "E2E_WEB_PORT": str(self.ports["web"]),
                "E2E_IDP_PORT": str(self.ports["idp"]),
                "E2E_SYSBOX_PORT": str(self.ports["sysbox"]),
                "E2E_WG_CONTROL_PORT": str(self.ports["wg_control"]),
                "E2E_WG_DATA_PORT": str(self.ports["wg_data"]),
                "E2E_POSTGRES_PORT": str(self.ports["postgres"]),
                "CYBERFIELD_MASTER_KEY": self.master_key,
                "CYBERFIELD_WG_CONTROL_TOKEN": self.control_token,
                "OAUTH_SUPER_ADMIN_STUDENT_ID": "e2e-admin",
            }
        )
        return env

    def endpoints(self) -> Endpoints:
        return Endpoints(
            web=f"http://127.0.0.1:{self.ports['web']}",
            sysbox=f"http://127.0.0.1:{self.ports['sysbox']}",
            postgres_port=self.ports["postgres"],
        )

    def _compose(self, *args: str, check: bool = True, capture_output: bool = False) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            ["docker", "compose", "-f", str(COMPOSE_FILE), *args],
            cwd=ROOT,
            env=self.environment(),
            text=True,
            check=check,
            capture_output=capture_output,
        )

    def _ensure_dsh_network(self) -> None:
        """Create the dedicated dsh network, reusing it if it already exists."""
        inspect = subprocess.run(
            ["docker", "network", "inspect", DSH_NETWORK], check=False, capture_output=True, text=True
        )
        if inspect.returncode != 0:
            subprocess.run(
                ["docker", "network", "create", "--subnet", DSH_SUBNET, DSH_NETWORK],
                check=True, capture_output=True, text=True,
            )

    def _remove_dsh_network(self) -> None:
        """Best-effort removal of the dedicated dsh network."""
        subprocess.run(
            ["docker", "network", "rm", DSH_NETWORK], check=False, capture_output=True, text=True
        )

    def start(self) -> Endpoints:
        check_wireguard_prerequisites()
        if subprocess.run(["ip", "link", "show", "cfwg0"], capture_output=True).returncode == 0:
            raise RuntimeError("cfwg0 已存在；E2E WireGuard 数据面不能与现有平台并行运行")
        self.artifact_dir.mkdir(parents=True, exist_ok=True, mode=0o700)
        self._ensure_dsh_network()
        self._compose("up", "-d", "--build", "--wait", "--wait-timeout", "180")
        return self.endpoints()

    def capture_diagnostics(self) -> None:
        self.artifact_dir.mkdir(parents=True, exist_ok=True, mode=0o700)
        result = self._compose("logs", "--no-color", check=False, capture_output=True)
        (self.artifact_dir / "compose.log").write_text(result.stdout + result.stderr, encoding="utf-8")

    def service_ip(self, service: str) -> str:
        """One compose service's address on the project network.

        The isolation acceptance needs a real destination inside the management
        range (172.16.0.0/12, where the platform's own containers live) rather
        than a rule snapshot: the address only proves something if the service
        actually answers there, which the caller checks separately.
        """
        container = self._compose("ps", "-q", service, capture_output=True).stdout.strip()
        if not container:
            raise RuntimeError(f"service {service} has no container in project {self.project}")
        inspect = subprocess.run(
            ["docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}\n{{end}}", container],
            check=True, capture_output=True, text=True,
        )
        addresses = [line.strip() for line in inspect.stdout.splitlines() if line.strip()]
        if not addresses:
            raise RuntimeError(f"service {service} has no network address")
        return addresses[0]

    def restart_data_plane(self) -> None:
        """Restart only the WireGuard data plane, leaving the control plane running.

        The data plane keeps its peers in memory, so the restart drops every
        handed-out access while the control plane's leases survive: exactly the
        state recovery has to repair. The E2E compose pins
        CYBERFIELD_WG_PRIVATE_KEY, so the server identity — and therefore every
        config already given to a team — stays valid across the restart.
        """
        self._compose("restart", "cyberfield-wg")
        self._wait_for_data_plane()

    def _wait_for_data_plane(self, *, timeout: float = 60.0) -> None:
        """Block until the data plane answers its (public) health endpoint again.

        ``compose restart`` returns as soon as the container is started, before
        the TUN device and the control listener are back, so recovery must not be
        measured from there.
        """
        health = f"http://127.0.0.1:{self.ports['wg_control']}/health"
        deadline = time.monotonic() + timeout
        while True:
            try:
                with urllib.request.urlopen(health, timeout=2) as response:
                    if response.status == 200:
                        return
            except (urllib.error.URLError, OSError):
                pass
            if time.monotonic() >= deadline:
                raise RuntimeError(f"data plane did not answer {health} again within {timeout:g}s")
            time.sleep(0.5)

    def stop(self) -> None:
        if os.environ.get("E2E_KEEP_STACK") == "1":
            print(f"E2E_KEEP_STACK=1: retaining Compose project {self.project} for diagnostics", flush=True)
            print(f"  docker compose -p {self.project} -f {COMPOSE_FILE} ps", flush=True)
            return
        self._compose("down", "--volumes", "--remove-orphans", check=False)
        self._remove_dsh_network()
