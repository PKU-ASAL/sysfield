"""A competition whose fleet changes while it runs.

Starts like the three-server guide: every host is brought up with `sysfield worker init` and `sysfield worker up`,
the control plane learns of them from their join files, and the registry is then moved into the database. A third
host is racked later and joins through `worker add` without restarting anything. An nginx in front of the stack
uses the production audit configuration, so every call by a team, an administrator or a service is on record.
"""
from __future__ import annotations

import json
import subprocess
import sys
import urllib.request
import time
from pathlib import Path
from types import SimpleNamespace

from tests.e2e.harness.multihost import GUEST_DATA, GUEST_ENV, GUEST_HOME, MultiHostStack, SYSBOX_PORT
from tests.e2e.harness.stack import Endpoints, ROOT, _free_port
from tests.e2e.support.audit import EXAMPLE, LOG_PATH, parse_audit_log, render_audit_conf

sys.path.insert(0, str(ROOT / "scripts"))
import worker_cli  # noqa: E402

AUDIT_IMAGE = "docker.1ms.run/library/nginx:1.27"
REGISTRY_VARIABLES = ("SYSFIELD_SYSBOX_WORKERS_JSON", "SYSFIELD_GATEWAYS_JSON", "SYSFIELD_OBSERVATION_WORKERS_JSON",
                      "SYSFIELD_SUBNET_INVENTORY_URLS")



def observation_capture_command(data_dir: str = GUEST_DATA, tail: int = 1500, excerpt_after: int = 5000) -> str:
    """The shell script that records a worker's observation state on the guest.

    Per container: its state (running, restarts, exit code, OOM), the raw log tail, and the last lines that are not
    BPF/kprobe load noise. Then the archive directory with sizes and times, which says whether anything was ever
    written for the topologies on this host. Everything is read-only."""
    names = "observation|tetragon|sysbox-agent"
    return (
        f"for c in $(docker ps -a --format '{{{{.Names}}}}' | grep -E '{names}'); do "
        "echo \"##### $c\"; "
        "docker inspect -f 'state={{.State.Status}} restarts={{.RestartCount}} exit={{.State.ExitCode}} oom={{.State.OOMKilled}} "
        "started={{.State.StartedAt}} finished={{.State.FinishedAt}}' $c 2>&1; "
        f"echo '--- raw tail ({tail})'; docker logs --timestamps --tail {tail} $c 2>&1; "
        f"echo '--- without BPF/kprobe lines (last of {excerpt_after})'; "
        f"docker logs --timestamps --tail {excerpt_after} $c 2>&1 | grep -v -E 'BPF|kprobe' | tail -200; "
        "done; "
        f"echo '##### archive tree {data_dir}/campaigns'; "
        f"sudo ls -la --time-style=full-iso {data_dir}/campaigns 2>&1 | head -60; "
        f"sudo find {data_dir}/campaigns -maxdepth 4 -type f -printf '%TY-%Tm-%TdT%TH:%TM:%TS %s %p\\n' 2>&1 | sort | tail -80"
    )

class ElasticStack(MultiHostStack):
    register_by_cli = True
    use_worker_up = True

    def __init__(self, lab, artifact_dir: Path, *, worker_capacity: int = 1, audit: bool = True):
        super().__init__(lab, artifact_dir, web_host_addr="0.0.0.0", worker_capacity=worker_capacity)
        self.audit = audit
        self.capacity = worker_capacity
        self.audit_port = _free_port()
        self.audit_name = f"{self.stack.project}-audit"
        self.audit_dir = self.stack.artifact_dir / "audit"
        self.log_lines: list[str] = []
        # A new deployment: the registry lives in the database from the first start and starts empty. None of the four
        # worker variables is set; every worker, the first included, joins with `worker add`.
        environment = {key: value for key, value in self.stack.extra_environment.items() if key not in REGISTRY_VARIABLES}
        self.stack.extra_environment = {**environment, "SYSFIELD_WORKER_REGISTRY": "database"}
        self.joined: list[str] = []
        # The proxy is the public origin, as the domain is in production: cookies and redirects are bound to it.
        if audit:
            self.stack.extra_environment = {**self.stack.extra_environment,
                                            "SYSFIELD_AUTH_ORIGIN": f"http://127.0.0.1:{self.audit_port}"}

    def log(self, message: str) -> None:
        line = f"[{time.strftime('%H:%M:%S')}] {message}"
        self.log_lines.append(line)
        print(line, flush=True)

    # ── the audit proxy ─────────────────────────────────

    def endpoints(self) -> Endpoints:
        inner = self.stack.endpoints()
        if not self.audit:
            return inner
        return Endpoints(web=f"http://127.0.0.1:{self.audit_port}", sysbox=inner.sysbox, postgres_port=inner.postgres_port)

    def direct_web(self) -> str:
        return f"http://127.0.0.1:{self.stack.ports['web']}"

    def start_audit_proxy(self) -> None:
        self.audit_dir.mkdir(parents=True, exist_ok=True, mode=0o755)
        (self.audit_dir / "logs").mkdir(exist_ok=True, mode=0o777)
        (self.audit_dir / "logs").chmod(0o777)
        conf = render_audit_conf(EXAMPLE.read_text(), listen_port=self.audit_port, upstream_port=self.stack.ports["web"])
        (self.audit_dir / "default.conf").write_text(conf)
        subprocess.run(["docker", "run", "-d", "--name", self.audit_name, "--network", "host",
                        "--label", f"sysfield.e2e.project={self.stack.project}",
                        "-v", f"{self.audit_dir / 'default.conf'}:/etc/nginx/conf.d/default.conf:ro",
                        "-v", f"{self.audit_dir / 'logs'}:/var/log/nginx", AUDIT_IMAGE],
                       check=True, capture_output=True, text=True)
        # `docker run -d` returns before nginx listens; the first request must not race it.
        deadline = time.monotonic() + 30
        while True:
            try:
                with urllib.request.urlopen(f"http://127.0.0.1:{self.audit_port}/health", timeout=3):
                    break
            except OSError:
                if time.monotonic() >= deadline:
                    raise RuntimeError("the audit proxy did not start answering")
                time.sleep(0.5)
        self.log(f"audit proxy on :{self.audit_port} in front of the web entrance :{self.stack.ports['web']}")

    def audit_text(self) -> str:
        path = self.audit_dir / "logs" / Path(LOG_PATH).name
        return path.read_text() if path.exists() else ""

    def audit_records(self) -> list[dict]:
        return parse_audit_log(self.audit_text())

    # ── the registry, in the database ───────────────────

    def registry_run(self):
        """`worker_cli` runs its one-shot commands through this: the api image of this run's control plane."""
        def run(*args, input=None):
            return self.stack._compose(*args, capture_output=True, input=input).stdout
        return run

    def start(self) -> Endpoints:
        """The control plane alone, with an empty fleet: no worker exists yet, and none is needed to start."""
        self.stack._check_mounted_configs()
        (self.stack.artifact_dir / "state").mkdir(parents=True, mode=0o700)
        self.stack._compose("build", "api", "web", "mock-uaaa")
        self.stack._compose("up", "-d", "--pull", "never", "--wait", "--wait-timeout", "240")
        self.log("control plane started with an empty worker registry")
        return self.stack.endpoints()

    def join_initial_workers(self, admin: str, names: list[str] | None = None) -> None:
        """Bring the hosts that are up from the start into the fleet: installed in parallel, joined one by one."""
        from concurrent.futures import ThreadPoolExecutor
        todo = [w for w in self.lab.workers if names is None or w.name in names]
        with ThreadPoolExecutor(max_workers=len(todo)) as pool:
            list(pool.map(self.bring_up_worker, todo))
        for worker in todo:
            self.join_worker(worker.name, admin)

    def worker_table(self, admin: str) -> dict[str, dict]:
        """name -> {state, capacity...} as `worker list` prints it (no tokens)."""
        listing = worker_cli.registry_command(None, "list", "--admin", admin, run=self.registry_run())
        table = {}
        for line in listing.splitlines():
            parts = line.split("\t")
            if len(parts) >= 3 and parts[0]:
                table[parts[0]] = {"state": parts[1], "capacity": parts[2], "line": line,
                                   "observation": "observation=true" in line, "sla": "sla=true" in line}
        return table

    def container_started_at(self, service: str) -> str:
        result = self.stack._compose("ps", "-q", service, capture_output=True)
        container = result.stdout.strip().splitlines()[0]
        return subprocess.run(["docker", "inspect", "-f", "{{.State.StartedAt}}", container], check=True,
                              capture_output=True, text=True).stdout.strip()

    # ── a host joining mid-competition ──────────────────

    def add_worker(self, name: str, admin: str) -> dict:
        """Boot a deferred host, set it up with `worker init` and `worker up`, then `worker add` from the control plane."""
        started = time.monotonic()
        worker = next(w for w in self.lab.config.workers if w.name == name)
        self.lab.boot(name)
        self.log(f"{name}: host booted in {time.monotonic() - started:.0f}s")
        self.bring_up_worker(worker)
        self.log(f"{name}: worker init and worker up finished")
        return {**self.join_worker(name, admin), "seconds": round(time.monotonic() - started, 1)}

    def join_worker(self, name: str, admin: str) -> dict:
        """`worker add` for a host that is already set up: the same command for the first worker and for every other."""
        started = time.monotonic()
        guest = self.lab.guests[name]
        join = self.stack.artifact_dir / f"{name}.join.json"
        join.write_bytes(guest.run(f"cat {GUEST_HOME}/worker.join.json").stdout)
        join.chmod(0o600)
        self.wait_agent_online(name)
        messages: list[str] = []
        args = SimpleNamespace(join_file=str(join), admin=admin, no_probe=False, scenarios=None, reason=None)
        worker_cli.add_to_database(args, None, out=lambda text: (messages.append(text), self.log(f"{name}: {text}")),
                                   run=self.registry_run())
        if self.capacity:
            worker_cli.run_database(SimpleNamespace(action="capacity", name=name, value=self.capacity, admin=admin,
                                                    reason="same limit as the other workers"), None, out=self.log,
                                    run=self.registry_run())
        self.joined.append(name)
        self.wait_registry_applied(len(self.joined))
        return {"seconds": round(time.monotonic() - started, 1), "messages": messages}

    def wait_registry_applied(self, workers: int, timeout: float = 60) -> None:
        """`worker add` says the running services pick the worker up within seconds. Placement that happens before
        they have is not a defect, so a caller that places something next waits until api has applied it."""
        needle = f"applied epoch"
        deadline = time.monotonic() + timeout
        while True:
            logs = self.stack._compose("logs", "--no-color", "api", capture_output=True).stdout
            applied = [line for line in logs.splitlines() if needle in line]
            if applied and f"({workers} workers)" in applied[-1]:
                return
            if time.monotonic() >= deadline:
                raise RuntimeError(f"api has not applied a registry of {workers} workers: {applied[-1:] }")
            time.sleep(2)

    def try_register_again(self, name: str, admin: str) -> bool:
        """Offer a known worker's join file to `worker add` once more; True when the registry refuses it."""
        guest = self.lab.guests[name]
        join = self.stack.artifact_dir / f"{name}.again.join.json"
        join.write_bytes(guest.run(f"cat {GUEST_HOME}/worker.join.json").stdout)
        join.chmod(0o600)
        try:
            worker_cli.registry_command(None, "add", "--join-file", "-", "--admin", admin,
                                        run=self.registry_run(), stdin=join.read_text())
        except subprocess.CalledProcessError:
            return True
        finally:
            join.unlink(missing_ok=True)
        return False

    def wait_agent_online(self, name: str, timeout: float = 120) -> None:
        deadline = time.monotonic() + timeout
        while True:
            try:
                if self.agent(name).get("status") == "online":
                    return
            except Exception:  # noqa: BLE001 - polled until the deadline
                pass
            if time.monotonic() >= deadline:
                raise RuntimeError(f"{name} did not come online")
            time.sleep(2)

    def cordon_worker(self, name: str, admin: str) -> None:
        args = SimpleNamespace(action="cordon", name=name, admin=admin, reason="E2E: draining")
        worker_cli.run_database(args, None, out=self.log, run=self.registry_run())

    def retire_is_refused(self, name: str, admin: str) -> bool:
        """True when `worker retire` refuses (for instance because the worker still holds environments)."""
        args = SimpleNamespace(action="retire", name=name, admin=admin, reason="E2E: trying early", carry_residue=False)
        try:
            worker_cli.run_database(args, None, out=self.log, run=self.registry_run())
        except subprocess.CalledProcessError:
            return True
        return False

    def retire_worker(self, name: str, admin: str, *, carry_residue: bool = False) -> str:
        run = self.registry_run()
        already = self.worker_table(admin)[name]["state"] == "cordoned"
        for action, reason in (("cordon", "leaving the fleet"), ("retire", "hardware returned")):
            if action == "cordon" and already:
                continue
            args = SimpleNamespace(action=action, name=name, admin=admin, reason=reason,
                                   carry_residue=carry_residue and action == "retire")
            worker_cli.run_database(args, None, out=self.log, run=run)
        return self.worker_table(admin)[name]["state"]

    # ── what the runtimes say they have, and the SLA probes ─────

    def room(self, worker: str) -> dict:
        """The worker's Sysbox's own remaining-capacity reading (the one placement reads)."""
        return self.sysbox(worker, f"/v1/agents/{worker}/capacity")

    def prometheus_url(self) -> str:
        out = self.stack._compose("port", "prometheus", "9090", capture_output=True).stdout.strip().splitlines()[-1]
        return f"http://{out}"

    def prom_query(self, expr: str) -> list[dict]:
        import urllib.parse
        url = f"{self.prometheus_url()}/api/v1/query?" + urllib.parse.urlencode({"query": expr})
        with urllib.request.urlopen(url, timeout=15) as response:
            body = json.load(response)
        assert body["status"] == "success", body
        return body["data"]["result"]

    def prom_alerts(self) -> list[dict]:
        with urllib.request.urlopen(f"{self.prometheus_url()}/api/v1/alerts", timeout=15) as response:
            return json.load(response)["data"]["alerts"]

    def collector_targets(self) -> str:
        """The SLA collector's current http_sd answer, asked from inside the compose network (through Prometheus's container)."""
        return self.stack._compose("exec", "-T", "prometheus", "wget", "-qO-", "http://sla-collector:39890/sd",
                                   capture_output=True).stdout

    def capture_prometheus(self, label: str) -> dict[str, str]:
        """What Prometheus and the collector showed at this moment, kept for a failure that needs it (never raises)."""
        from tests.e2e.support.prom_evidence import capture_prometheus
        slug = "".join(c if c.isalnum() else "-" for c in label.lower()).strip("-")[:60] or "stage"
        target = self.stack.artifact_dir / "diagnostics" / f"prometheus-{slug}"
        outcome = capture_prometheus(target, query=self.prom_query, alerts=self.prom_alerts, targets=self.collector_targets)
        self.log(f"prometheus state saved to {target}: {outcome}")
        # The control plane's own logs at the moment of failure: the stack is gone by the time diagnostics run.
        for service in ("gateway", "api"):
            try:
                logs = self.stack._compose("logs", "--no-color", "--timestamps", "--tail", "400", service, capture_output=True).stdout
                text = logs if isinstance(logs, str) else logs.decode(errors="replace")
            except Exception as error:  # noqa: BLE001
                text = f"[could not capture: {type(error).__name__}: {error}]"
            try:
                (target / f"{service}.log").write_text(text if text.strip() else "[captured, but empty]")
            except OSError:
                pass
        # Each worker's observation services, live: who reads and who writes the archive the detector consumes.
        for worker in self.lab.workers:
            self.capture_worker_observation(worker.name, target)
        return outcome

    def capture_worker_observation(self, name: str, target: Path) -> None:
        """What one worker's observation services were doing, kept whole (never raises).

        The first version of this capture dropped every line mentioning BPF or kprobe and took the last 200 lines
        afterwards; Tetragon's start-up output is almost all of those, so a worker whose archive never filled left an
        empty file (2026-11-25, a detection source that stayed pending for 19 minutes). Now the raw tail is kept
        as it is, next to a short excerpt without the BPF noise, the containers' states and the archive tree."""
        try:
            guest = self.lab.guests.get(name)
            if guest is None:
                return
            done = guest.run(observation_capture_command(), check=False, timeout=120)
            text = done.stdout.decode(errors="replace") if isinstance(done.stdout, bytes) else str(done.stdout)
            text = text if text.strip() else "[captured, but empty]"
        except Exception as error:  # noqa: BLE001
            text = f"[could not capture: {type(error).__name__}: {error}]"
        try:
            target.mkdir(parents=True, exist_ok=True)
            (target / f"{name}-observation.log").write_text(text)
        except OSError:
            pass

    def blackbox(self, worker: str, action: str) -> str:
        """Stop or start only the worker's service probe (the rest of the worker keeps running)."""
        assert action in ("stop", "start", "status")
        guest = self.lab.guests[worker]
        if action == "status":
            return guest.text("docker ps --filter name=blackbox --format '{{.Names}} {{.Status}}'").strip()
        guest.run(f"cd {GUEST_HOME} && python3 scripts/compose.py --env-file {GUEST_ENV} -- {action} blackbox", timeout=120)
        self.log(f"{worker}: blackbox {action}")
        return ""

    # ── a worker host failing and coming back ───────────

    def worker_stack(self, name: str, action: str) -> None:
        """Stop or start every container of a worker's stack: the host's services all vanish, or all return.

        The guest itself stays up, so its Docker and the environments' containers survive a `stop` of the worker
        stack only if they are outside it; the environments belong to that host's Sysbox and keep running."""
        assert action in ("stop", "start")
        self.lab.guests[name].run(
            f"cd {GUEST_HOME} && python3 scripts/compose.py --env-file {GUEST_ENV} -- {action}", timeout=300)
        self.log(f"{name}: worker stack {action}ped" if action == "stop" else f"{name}: worker stack started")

    # ── teardown and diagnostics ────────────────────────

    def stop(self) -> None:
        super().stop()
        subprocess.run(["docker", "rm", "-f", self.audit_name], check=False, capture_output=True)

    def capture_diagnostics(self) -> None:
        super().capture_diagnostics()
        target = self.stack.artifact_dir / "diagnostics"
        target.mkdir(parents=True, exist_ok=True)
        try:
            (target / "elastic-steps.log").write_text("\n".join(self.log_lines) + "\n")
            (target / "audit.jsonl").write_text(self.audit_text())
            logs = subprocess.run(["docker", "logs", "--tail", "300", self.audit_name], capture_output=True, text=True)
            (target / "audit-proxy.log").write_text(logs.stdout + logs.stderr)
        except Exception:  # noqa: BLE001 - diagnostics must not mask the failure
            pass
