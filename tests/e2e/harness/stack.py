from __future__ import annotations

import os
import json
import secrets
import shutil
import socket
import stat
import subprocess
import time
import sys
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass, field
from pathlib import Path


ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / 'scripts'))
from instance import resolve_instance
from compose import compose_argv
COMPOSE_FILE = ROOT / "deploy" / "compose.yaml"
COMPOSE_FILES = (COMPOSE_FILE, ROOT / 'tests/e2e/compose.override.yaml')

# Read-only snapshots written only from capture_diagnostics. They answer "why
# did the assignment never become ready" after the stack and its volumes are
# gone; psql executes each statement and prints every result.
PLATFORM_DIAGNOSTIC_SQL = (
    "SELECT id, state FROM campaigns; "
    "SELECT id, team_id, active, outcome, generation, failure_class, failure_message "
    "FROM assignments ORDER BY id; "
    "SELECT assignment_id, intent, status, attempts, last_error, error_class, "
    "operation_key, topology, generation, intent_revision, apply_revision, input_digest, external_ref, version "
    "FROM assignment_runtime_operations ORDER BY created_at; "
    "SELECT assignment_id, state FROM assignment_cleanup; "
    "SELECT assignment_id, occurred_at, from_phase, to_phase, reason, message "
    "FROM assignment_events ORDER BY occurred_at DESC LIMIT 40;"
)
SYSBOX_DIAGNOSTIC_SQL = (
    "SELECT topology, data->>'serial' AS serial, data->'state'->>'topology_uid' AS topology_uid "
    "FROM sysbox_lifecycle_aggregates; "
    "SELECT topology, id, data->>'op' AS op, status, agent_id, attempt, data->>'error' AS error "
    "FROM sysbox_runs ORDER BY updated_at DESC LIMIT 20; "
    "SELECT topology, agent_id, protocol, bound_at FROM sysbox_topology_placements; "
    "SELECT * FROM sysbox_agents;"
)
VM_COMPOSE_FILES = (
    ROOT / 'deploy/optional/vm/compose.vm.yml',
    ROOT / 'deploy/optional/vm/compose.sysfield.vm.yml',
)
E2E_ENV = ROOT / 'tests/e2e/env/e2e.env'
_CLAIMED_PORTS: set[int] = set()

# The dsh contestant runs on a dedicated Docker network whose subnet matches the
# sysfield-access dshCIDR (see cmd/sysfield-access/main.go), so the data plane's
# source-IP isolation rules for the untrusted dsh container actually match.
DSH_NETWORK = "sysfield-dsh"
DSH_SUBNET = "172.30.252.0/24"


def check_wireguard_prerequisites() -> None:
    if shutil.which("wg-quick") is None:
        raise RuntimeError("e2e requires wg-quick on the host")
    if shutil.which("ip") is None:
        raise RuntimeError("e2e requires ip on the host")
    if not Path("/dev/net/tun").exists():
        raise RuntimeError("e2e requires /dev/net/tun")
    if os.geteuid() != 0:
        raise RuntimeError("e2e must run as root with CAP_NET_ADMIN")
    _check_netns_capability()


def _check_netns_capability() -> None:
    """Probe CAP_NET_ADMIN by creating and deleting a throwaway network namespace."""
    name = f"cfprobe-{secrets.token_hex(4)}"
    add = subprocess.run(["ip", "netns", "add", name], check=False, capture_output=True, text=True)
    if add.returncode != 0:
        raise RuntimeError("e2e requires ip netns and CAP_NET_ADMIN")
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
    owns_dsh_network: bool = False
    profiles: tuple[str, ...] = ("access",)
    private_key: str | None = None
    vm: bool = False
    compose_files: tuple[Path, ...] = COMPOSE_FILES
    reconcile_workers: int = 1
    observation_volume_id: str = ""
    observation_mounted: bool = False
    agent_id: str | None = None
    # Settings of a particular layout (e.g. remote workers), applied last.
    extra_environment: dict[str, str] = field(default_factory=dict)

    @classmethod
    def create(cls, artifact_dir: Path, *, profiles: tuple[str, ...] = ("access",), vm: bool = False) -> "Stack":
        workers = int(os.environ.get('E2E_RECONCILE_WORKERS', '1'))
        if not 1 <= workers <= 64:
            raise ValueError('E2E_RECONCILE_WORKERS must be between 1 and 64')
        ports = {name: _free_port() for name in ("web", "idp", "sysbox", "wg_control", "wg_data", "postgres", "sysbox_postgres", "api", "gateway")}
        if "observe" in profiles:
            ports.update({name: _free_port() for name in ("loki", "prometheus", "grafana", "process_exporter", "blackbox")})
        return cls(
            profiles=profiles,
            reconcile_workers=workers,
            observation_volume_id=secrets.token_hex(16) if "observe" in profiles else "",
            artifact_dir=artifact_dir.resolve(),
            project=f"sysfield-e2e-{secrets.token_hex(5)}",
            ports=ports,
            master_key=secrets.token_hex(32),
            control_token=secrets.token_hex(32),
            vm=vm,
            compose_files=COMPOSE_FILES + VM_COMPOSE_FILES if vm else COMPOSE_FILES,
        )

    def environment(self) -> dict[str, str]:
        # Explicit deployment overrides must never inherit production secrets or paths.
        prefixes = ('SYSFIELD_', 'SYSBOX_', 'OAUTH_', 'LOCAL_ADMIN_', 'COMPOSE_', 'E2E_', 'GRAFANA_', 'LOKI_', 'PROMETHEUS_', 'PROCESS_EXPORTER_')
        env = {k: v for k, v in os.environ.items() if not k.startswith(prefixes) and k not in {'PROJECT', 'PROFILES', 'BACKUP_DIR'}}
        if os.environ.get('E2E_OBSERVATION_SOURCE_IMAGE'):
            env['SYSFIELD_TETRAGON_IMAGE'] = os.environ['E2E_OBSERVATION_SOURCE_IMAGE']
        if os.environ.get('SYSBOX_IMAGE'):
            env['SYSBOX_IMAGE'] = os.environ['SYSBOX_IMAGE']
        env.update(
            {
                "COMPOSE_PROJECT_NAME": self.project,
                "SYSFIELD_RECONCILE_WORKERS": str(self.reconcile_workers),
                "COMPOSE_PROFILES": ",".join(self.profiles),
                "SYSFIELD_DATA_DIR": str(self.artifact_dir / 'state'),
                "SYSFIELD_API_HOST_PORT": str(self.ports['api']),
                "SYSFIELD_GATEWAY_HOST_PORT": str(self.ports['gateway']),
                "SYSFIELD_WEB_PORT": str(self.ports['web']),
                "SYSBOX_API_HOST_PORT": str(self.ports['sysbox']),
                "SYSBOX_API_HOST_ADDR": "127.0.0.1",
                "SYSBOX_POSTGRES_HOST_PORT": str(self.ports['sysbox_postgres']),
                "SYSBOX_AGENT_API": f"http://127.0.0.1:{self.ports['sysbox']}",
                "SYSBOX_AGENT_ID": self.agent_id or f"e2e-{self.project}",
                "SYSBOX_AGENT_SUBSTRATES": "docker",
                "SYSBOX_API_TOKEN": "",  # Dedicated local E2E API; never inherit production token.
                "SYSFIELD_WG_ENDPOINT": f"127.0.0.1:{self.ports['wg_data']}",
                "SYSFIELD_WG_LISTEN_ADDR": f"0.0.0.0:{self.ports['wg_control']}",
                "SYSFIELD_WG_URL": f"http://host.docker.internal:{self.ports['wg_control']}",
                "SYSFIELD_AUTH_ORIGIN": f"http://127.0.0.1:{self.ports['web']}",
                "OAUTH_ISSUER": f"http://127.0.0.1:{self.ports['idp']}",
                "OAUTH_AUTHORIZE_URL": f"http://127.0.0.1:{self.ports['idp']}/oauth/authorize",
                "OAUTH_TOKEN_URL": "http://mock-uaaa:8080/oauth/token",
                "OAUTH_USERINFO_URL": "http://mock-uaaa:8080/oauth/userinfo",
                "OAUTH_JWKS_URL": "http://mock-uaaa:8080/api/public/jwks",
                "E2E_ARTIFACT_DIR": str(self.artifact_dir),
                "E2E_WEB_PORT": str(self.ports["web"]),
                "E2E_IDP_PORT": str(self.ports["idp"]),
                "E2E_SYSBOX_PORT": str(self.ports["sysbox"]),
                "E2E_WG_CONTROL_PORT": str(self.ports["wg_control"]),
                "E2E_WG_DATA_PORT": str(self.ports["wg_data"]),
                "E2E_POSTGRES_PORT": str(self.ports["postgres"]),
                "SYSFIELD_MASTER_KEY": self.master_key,
                "SYSFIELD_WG_CONTROL_TOKEN": self.control_token,
                "OAUTH_SUPER_ADMIN_STUDENT_ID": "e2e-admin",
            }
        )
        if self.private_key is not None:
            env['SYSFIELD_WG_PRIVATE_KEY'] = self.private_key
        if 'observe' in self.profiles:
            env.update({
                'SYSFIELD_OBS_VOLUME_ID': self.observation_volume_id,
                'SYSFIELD_OBS_MAX_BYTES': str(8 * 1024**3),
                'LOKI_HOST_PORT': str(self.ports['loki']),
                'PROMETHEUS_HOST_PORT': str(self.ports['prometheus']),
                'GRAFANA_HOST_PORT': str(self.ports['grafana']),
                'PROCESS_EXPORTER_HOST_PORT': str(self.ports['process_exporter']),
                'E2E_BLACKBOX_PORT': str(self.ports['blackbox']),
                'E2E_PROMETHEUS_CONFIG': str(self.artifact_dir / 'prometheus.yml'),
                'SYSFIELD_TETRAGON_RUN_DIR': str(self.artifact_dir / 'state/tetragon-run'),
            })
        if self.vm:
            env['SYSFIELD_VM_ENABLED'] = 'true'
            # The Firecracker overlay mounts these host paths; pass through only
            # operator-provided values (never inherited production paths).
            for key in ('SYSBOX_FIRECRACKER_BINARY', 'SYSBOX_VM_ARTIFACT_DIR', 'SYSBOX_KVM_DEVICE', 'SYSBOX_VM_AGENT_ID'):
                if os.environ.get(key):
                    env[key] = os.environ[key]
        env.update(self.extra_environment)
        return env

    def endpoints(self) -> Endpoints:
        return Endpoints(
            web=f"http://127.0.0.1:{self.ports['web']}",
            sysbox=f"http://127.0.0.1:{self.ports['sysbox']}",
            postgres_port=self.ports["postgres"],
        )

    def _compose(self, *args: str, check: bool = True, capture_output: bool = False,
                 input: str | None = None) -> subprocess.CompletedProcess[str]:
        environment = self.environment()
        instance = resolve_instance(project=self.project, env_file=E2E_ENV, caller_cwd=ROOT,
                                    environ=environment, profiles=self.profiles)
        return subprocess.run(
            compose_argv(instance, compose_files=self.compose_files, args=args),
            cwd=ROOT,
            env=instance.environment(environment),
            text=True,
            check=check,
            capture_output=capture_output,
            input=input,
        )

    def _ensure_dsh_network(self) -> None:
        """Reuse only this run's network; a familiar name is not ownership."""
        result = subprocess.run(['docker', 'network', 'inspect', DSH_NETWORK],
                                check=False, capture_output=True, text=True)
        if result.returncode != 0:
            if not any(message in result.stderr.lower() for message in ('not found', 'no such network')):
                raise RuntimeError('cannot determine dsh network ownership')
            subprocess.run(['docker', 'network', 'create', '--subnet', DSH_SUBNET,
                            '--label', 'sysfield.e2e.project=' + self.project, DSH_NETWORK],
                           check=True, capture_output=True, text=True)
        else:
            try:
                network = json.loads(result.stdout)[0]
                owner = (network.get('Labels') or {}).get('sysfield.e2e.project')
                subnets = {entry['Subnet'] for entry in network['IPAM']['Config']}
            except (ValueError, KeyError, IndexError, TypeError):
                raise RuntimeError('cannot verify dsh network ownership') from None
            if owner != self.project or subnets != {DSH_SUBNET}:
                raise RuntimeError('dsh network ownership/subnet conflict; use a dedicated runner')
        self.owns_dsh_network = True

    def _remove_dsh_network(self) -> None:
        if not self.owns_dsh_network:
            return
        result = subprocess.run(['docker', 'network', 'inspect', DSH_NETWORK],
                                check=True, capture_output=True, text=True)
        network = json.loads(result.stdout)[0]
        if (network.get('Labels') or {}).get('sysfield.e2e.project') != self.project:
            raise RuntimeError('dsh network ownership changed; refusing removal')
        subprocess.run(['docker', 'network', 'rm', DSH_NETWORK], check=True, capture_output=True, text=True)
        self.owns_dsh_network = False

    def prepare_prometheus_config(self) -> Path:
        self.artifact_dir.mkdir(parents=True, exist_ok=True, mode=0o700)
        source = ROOT / 'deploy/config/prometheus/prometheus.yml'
        target = self.artifact_dir / 'prometheus.yml'
        target.write_text(source.read_text().replace('host.docker.internal:9115',
                          f"host.docker.internal:{self.ports['blackbox']}"))
        # This generated routing-only configuration contains no credentials.
        # Prometheus runs as nobody; preserve a private artifact directory but
        # make this explicitly bind-mounted public config readable in its container.
        target.chmod(0o644)
        return target

    def prepare_observation_storage(self) -> None:
        """Provision real, run-owned dedicated storage; never bypass the gate."""
        target = self.artifact_dir / 'state/campaigns'
        if self.observation_mounted:
            marker = target / '.sysfield-observation-volume'
            if not target.is_mount() or not marker.is_file() or marker.read_text().strip() != self.observation_volume_id:
                raise RuntimeError('owned observation mount/identity changed')
            return
        root_text = os.environ.get('E2E_OBSERVATION_STORAGE_ROOT', '')
        if not root_text:
            raise RuntimeError('observe E2E requires E2E_OBSERVATION_STORAGE_ROOT on a dedicated disk')
        root = Path(root_text)
        if not root.is_absolute() or not root.is_dir() or root.is_symlink():
            raise RuntimeError('observation test storage root must be an existing absolute directory')
        if root.stat().st_dev == Path('/').stat().st_dev:
            raise RuntimeError('observation test storage must not use the system filesystem')
        source = root / self.project
        source.mkdir(mode=0o700)  # Existing paths are not run-owned.
        (source / '.sysfield-observation-volume').write_text(self.observation_volume_id + '\n')
        target = self.artifact_dir / 'state/campaigns'
        target.mkdir(parents=True, mode=0o700)
        if target.is_mount() or any(target.iterdir()):
            raise RuntimeError('refusing to hide existing observation test state')
        subprocess.run(['mount', '--bind', str(source), str(target)], check=True, capture_output=True, text=True)
        self.observation_mounted = True

    def _check_mounted_configs(self) -> None:
        """Mounted configs must be readable by their container users.

        A checkout under umask 077 leaves deploy/config at 0600; Loki,
        Prometheus and Grafana then crash-loop, and the failure only shows up
        much later as an online-observation 502. Fail before compose starts.
        """
        root = ROOT / "deploy" / "config"
        unreadable = []
        for path in root.rglob("*"):
            mode = stat.S_IMODE(path.stat().st_mode)
            needed = 0o001 if path.is_dir() else 0o004
            if mode & needed == 0:
                unreadable.append(path)
        if unreadable:
            raise RuntimeError(
                "deploy/config is not readable by container users (checkout umask?); "
                "run `chmod -R a+rX deploy/config`. First unreadable path: "
                f"{unreadable[0]}"
            )

    def start(self) -> Endpoints:
        if not os.environ.get("SYSBOX_IMAGE"):
            raise ValueError("E2E requires an explicit verified SYSBOX_IMAGE for API and agent")
        check_wireguard_prerequisites()
        self._check_mounted_configs()
        if 'observe' in self.profiles and not Path('/sys/kernel/btf/vmlinux').is_file():
            raise RuntimeError('e2e-observability requires host kernel BTF at /sys/kernel/btf/vmlinux')
        if subprocess.run(["ip", "link", "show", "cfwg0"], capture_output=True).returncode == 0:
            raise RuntimeError("cfwg0 已存在；E2E WireGuard 数据面不能与现有平台并行运行")
        self.artifact_dir.mkdir(parents=True, exist_ok=True, mode=0o700)
        self._ensure_dsh_network()
        if "observe" in self.profiles:
            self.prepare_observation_storage()
            self.prepare_prometheus_config()
        setup = [sys.executable, str(ROOT / 'scripts/sysbox_setup.py')]
        subprocess.run(setup + ['prepare', '--env-file', str(E2E_ENV)], cwd=ROOT, env=self.environment(), check=True)
        self._compose("up", "-d", "--wait", "--wait-timeout", "60", "sysbox-api")
        subprocess.run(setup + ['enroll', '--env-file', str(E2E_ENV)], cwd=ROOT, env=self.environment(), check=True)
        self._compose("up", "-d", "--build", "--wait", "--wait-timeout", "180")
        return self.endpoints()

    def capture_diagnostics(self) -> None:
        """Persist compose logs, both databases and topology conditions.

        This runs from a fixture teardown, so it must never raise: a failed
        capture would mask the assertion that actually failed the test. Every
        section is written independently and keeps its own error.
        """
        self.artifact_dir.mkdir(parents=True, exist_ok=True, mode=0o700)
        diagnostics = self.artifact_dir / "diagnostics"
        diagnostics.mkdir(exist_ok=True, mode=0o700)
        try:
            result = self._compose("logs", "--no-color", check=False, capture_output=True)
            (self.artifact_dir / "compose.log").write_text(result.stdout + result.stderr, encoding="utf-8")
        except Exception as error:  # noqa: BLE001 - diagnostics must not mask the failure
            (diagnostics / "compose-log-error.txt").write_text(str(error), encoding="utf-8")
        self._capture_sql(diagnostics / "platform-postgres.sql", "postgres", "sysfield", PLATFORM_DIAGNOSTIC_SQL)
        self._capture_sql(diagnostics / "sysbox-postgres.sql", "sysbox-postgres", "sysbox", SYSBOX_DIAGNOSTIC_SQL)
        self._capture_topologies(diagnostics / "topologies.jsonl")

    def _capture_sql(self, target: Path, service: str, user: str, sql: str) -> None:
        try:
            result = self._compose(
                "exec", "-T", service, "psql", "-U", user, "-d", user,
                "-P", "pager=off", "-A", "-F", " | ", "-c", sql,
                check=False, capture_output=True,
            )
            target.write_text(result.stdout + result.stderr, encoding="utf-8")
        except Exception as error:  # noqa: BLE001 - see capture_diagnostics
            target.write_text(f"diagnostic capture failed: {error}\n", encoding="utf-8")

    def _capture_topologies(self, target: Path) -> None:
        """Ask the sysbox API what it observed, not what the platform recalls."""
        runs = self.artifact_dir / "state/sysbox/runs"
        names = sorted(p.name for p in runs.iterdir() if p.is_dir() and not p.name.startswith(".")) if runs.is_dir() else []
        lines: list[str] = []
        for name in names:
            url = f"{self.endpoints().sysbox.rstrip('/')}/v1/topologies/{urllib.parse.quote(name)}"
            try:
                with urllib.request.urlopen(url, timeout=10) as response:
                    lines.append(json.dumps(json.load(response), ensure_ascii=False, indent=2))
            except Exception as error:  # noqa: BLE001 - see capture_diagnostics
                lines.append(json.dumps({"topology": name, "error": str(error)}, ensure_ascii=False))
        try:
            target.write_text("\n".join(lines) + ("\n" if lines else ""), encoding="utf-8")
        except OSError:
            pass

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
        SYSFIELD_WG_PRIVATE_KEY, so the server identity — and therefore every
        config already given to a team — stays valid across the restart.
        """
        self._compose("restart", "access")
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

    def restart_sysbox_api(self) -> None:
        """Restart the Sysbox API container; wait until its health endpoint recovers."""
        self._compose("restart", "sysbox-api")
        self._wait_for_sysbox_api()

    def restart_sysbox_agent(self) -> None:
        """Restart the Sysbox agent container; wait until an agent reports online."""
        self._compose("restart", "sysbox-agent")
        self._wait_for_sysbox_agent()

    def _wait_for_sysbox_api(self, *, timeout: float = 90.0) -> None:
        health = f"http://127.0.0.1:{self.ports['sysbox']}/v1/health"
        deadline = time.monotonic() + timeout
        while True:
            try:
                with urllib.request.urlopen(health, timeout=2) as response:
                    if response.status == 200:
                        return
            except (urllib.error.URLError, OSError):
                pass
            if time.monotonic() >= deadline:
                raise RuntimeError(f"sysbox-api did not answer {health} again within {timeout:g}s")
            time.sleep(0.5)

    def _wait_for_sysbox_agent(self, *, timeout: float = 90.0) -> None:
        url = f"http://127.0.0.1:{self.ports['sysbox']}/v1/agents"
        deadline = time.monotonic() + timeout
        while True:
            try:
                with urllib.request.urlopen(url, timeout=2) as response:
                    agents = json.load(response).get('agents', [])
                if any(a.get('status') == 'online' for a in agents):
                    return
            except (urllib.error.URLError, OSError, ValueError):
                pass
            if time.monotonic() >= deadline:
                raise RuntimeError(f"sysbox-agent did not return online within {timeout:g}s")
            time.sleep(0.5)

    def stop(self) -> None:
        if os.environ.get("E2E_KEEP_STACK") == "1":
            print(f"E2E_KEEP_STACK=1: retaining Compose project {self.project} for diagnostics", flush=True)
            print(f"  docker compose -p {self.project} -f {COMPOSE_FILE} ps", flush=True)
            return
        self._compose("down", "--volumes", "--remove-orphans", check=False)
        if self.observation_mounted:
            self._release_observation_mount()
        self._remove_dsh_network()

    def _release_observation_mount(self, *, timeout: float = 30.0) -> None:
        """Detach the run-owned bind mount without masking the test result.

        Container removal releases the bind mount asynchronously, so a single
        immediate ``umount`` can still see EBUSY. Retry for a bounded window and
        leave the mount in place when the stack genuinely did not stop; pytest
        will then report the retained temporary directory instead of a teardown
        exception that hides the assertion.
        """
        target = self.artifact_dir / "state/campaigns"
        deadline = time.monotonic() + timeout
        while True:
            attempt = subprocess.run(
                ["umount", str(target)], check=False, capture_output=True, text=True
            )
            if attempt.returncode == 0:
                self.observation_mounted = False
                return
            if time.monotonic() >= deadline:
                return
            time.sleep(0.5)
