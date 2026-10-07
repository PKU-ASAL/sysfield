"""Opt-in R1 protocol observer using an isolated API and a non-executing agent.

Runs the supplied binary with new /tmp workspaces and an explicitly disposable
PostgreSQL database. It never connects to an existing API or a real agent.
Requires an explicitly confirmed empty fixture database with no registered agents.
Outputs API/queue observations, not proof of provider execution or cleanup.
Never publish config.json or server.log: they may contain database credentials.
"""

from __future__ import annotations
import argparse
import concurrent.futures
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
from urllib.parse import parse_qs, urlsplit


class Probe:
    def __init__(self, binary: str, database: str, directory: Path):
        self.database = database
        self.directory = directory
        self.events = []
        with socket.socket() as s:
            s.bind(("127.0.0.1", 0))
            self.port = s.getsockname()[1]
        self.base = f"http://127.0.0.1:{self.port}"
        self.config = directory / "config.json"
        self.config.write_text(
            json.dumps(
                {
                    "version": 1,
                    "api": {"listen": f"127.0.0.1:{self.port}"},
                    "paths": {
                        "home": str(directory),
                        "cache": str(directory / "cache"),
                        "workspaces_dir": str(directory / "workspaces"),
                        "runs_dir": str(directory / "runs"),
                    },
                    "state": {"backend": database},
                    "supervisor": {"policy": "observe_only", "interval": "1h"},
                }
            )
        )
        self.config.chmod(0o600)
        self.binary = binary
        self.process = None
        self.log = (directory / "server.log").open("a")

    def start(self):
        env = {k: v for k, v in os.environ.items() if not k.startswith("SYSBOX_")}
        self.process = subprocess.Popen(
            [self.binary, "serve", "--config", str(self.config)],
            env=env,
            stdout=self.log,
            stderr=subprocess.STDOUT,
        )
        for _ in range(100):
            if self.process.poll() is not None:
                raise RuntimeError("isolated API failed to start; see server.log")
            try:
                if self.call("GET", "/v1/health")[0] == 200:
                    return
            except OSError:
                pass
            time.sleep(0.05)
        raise RuntimeError("API readiness timeout")

    def stop(self):
        if self.process and self.process.poll() is None:
            self.process.terminate()
            try:
                self.process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                self.process.kill()
                self.process.wait(timeout=5)

    def call(self, method, path, body=None, key=None, timeout=5):
        headers = {"Content-Type": "application/json"}
        if key:
            headers["Idempotency-Key"] = key
        data = (
            json.dumps(body).encode()
            if body is not None
            else (b"" if method == "POST" else None)
        )
        req = urllib.request.Request(
            self.base + path, data=data, headers=headers, method=method
        )
        try:
            with urllib.request.urlopen(req, timeout=timeout) as r:
                raw = r.read()
                return r.status, json.loads(raw) if raw else None
        except urllib.error.HTTPError as e:
            raw = e.read()
            try:
                return e.code, json.loads(raw)
            except ValueError:
                return e.code, {"error": "non-JSON response"}

    def note(self, case, **fields):
        # Responses may echo credentials or backend details. Persist only an
        # allowlist of protocol fields; never include arbitrary error text.
        response = fields.pop("response", None)
        if isinstance(response, dict):
            if isinstance(response.get("run_id"), str):
                fields["run_id"] = response["run_id"]
            if response.get("error"):
                fields["error_category"] = "server_error"
        self.events.append({"case": case, **fields})
        print(json.dumps(self.events[-1]), flush=True)

    def require_empty_agents(self):
        status, response = self.call("GET", "/v1/agents")
        if status != 200 or not isinstance(response, dict):
            raise RuntimeError("cannot verify empty agent registry; refusing probe")
        agents = response.get("agents")
        if not isinstance(agents, list) or agents:
            raise RuntimeError("agent registry is not explicitly empty; refusing probe")

    def agent(self):
        status, _ = self.call(
            "POST",
            "/v1/agents",
            {"id": "r1-agent", "capabilities": ["network", "docker"]},
        )
        assert status == 201

    def apply(self, topology):
        return self.call(
            "POST",
            f"/v1/topologies/{topology}/apply",
            {"revision": self.revision, "inputs": {}},
        )

    def complete(self, run_id):
        status, run = self.call("GET", "/v1/runs/" + run_id)
        assert status == 200, "run query failed"
        run["status"] = "done"
        return self.call(
            "POST", f"/v1/agents/r1-agent/runs/{run_id}/complete", {"run": run}
        )

    def commands_for(self, run_id):
        code, data = self.call("GET", "/v1/agents/r1-agent/commands/list")
        if code != 200:
            return {"available": False, "http_status": code}
        commands = data.get("commands", [])
        return sum(
            1
            for c in commands
            if c.get("run", {}).get("id") == run_id or c.get("id") == "run-" + run_id
        )

    def storage_fault(self, container):
        info = json.loads(subprocess.check_output(["docker", "inspect", container]))[0]
        labels = info["Config"].get("Labels") or {}
        if labels.get("cyberfield.r1") != "true" or not info["State"]["Running"]:
            raise RuntimeError(
                "fault injection requires a running labelled R1 container"
            )
        database = urlsplit(self.database)
        bindings = info["NetworkSettings"].get("Ports", {}).get("5432/tcp") or []
        if not any(
            binding.get("HostPort") == str(database.port or 5432)
            and binding.get("HostIp") in ("127.0.0.1", "0.0.0.0", "::")
            for binding in bindings
        ):
            raise RuntimeError("fault container does not match the database endpoint")
        configured = info["HostConfig"].get("PortBindings", {}).get("5432/tcp") or []
        if not any(
            binding.get("HostPort") == str(database.port or 5432)
            for binding in configured
        ):
            raise RuntimeError(
                "fault fixture requires a fixed host port across restart"
            )
        data_directory = "/var/lib/postgresql/data"
        for value in info["Config"].get("Env") or []:
            if value.startswith("PGDATA="):
                data_directory = value.split("=", 1)[1]
        mounts = [
            mount
            for mount in info.get("Mounts", [])
            if data_directory == mount["Destination"]
            or data_directory.startswith(mount["Destination"].rstrip("/") + "/")
        ]
        if not mounts or any(mount["Type"] == "tmpfs" for mount in mounts):
            raise RuntimeError(
                "database data must use persistent fixture storage, not tmpfs"
            )
        other_dir = Path(tempfile.mkdtemp(prefix="cyberfield-r1-sysbox-other-"))
        other = Probe(self.binary, self.database, other_dir)
        stopped = False
        external_run = None
        try:
            other.start()
            other.agent()
            other.revision = self.revision
            code, result = other.apply("r1-other-api")
            if code != 202 or not isinstance(result, dict) or not result.get("run_id"):
                raise RuntimeError(
                    "could not create isolated run for storage-fault probe"
                )
            external_run = result["run_id"]
            code, before = self.call("GET", "/v1/runs/" + external_run)
            self.note(
                "cross_process_run_before_fault",
                status=code,
                visible=code == 200 and before.get("id") == external_run,
            )
            # Some deployed versions only load other processes' runs at startup.
            # Establish a visible baseline before attributing anything to outage.
            self.stop()
            self.start()
            code, before = self.call("GET", "/v1/runs/" + external_run)
            if code != 200 or before.get("id") != external_run:
                raise RuntimeError(
                    "run not visible before fault; refusing ambiguous experiment"
                )
            self.note("run_visible_after_api_restart", status=code, run_id=external_run)
            code, uncached = other.apply("r1-uncached-api")
            if code != 202 or not uncached.get("run_id"):
                raise RuntimeError("could not create uncached fixture run")
            uncached_run = uncached["run_id"]
            subprocess.run(
                ["docker", "stop", container], check=True, stdout=subprocess.DEVNULL
            )
            stopped = True
            code, result = self.call("GET", "/v1/runs/" + external_run, timeout=15)
            self.note(
                "cached_run_with_store_down",
                status=code,
                run_status=result.get("status"),
            )
            code, result = self.call("GET", "/v1/runs/" + uncached_run, timeout=15)
            self.note(
                "uncached_persisted_run_with_store_down", status=code, response=result
            )
        finally:
            try:
                if stopped:
                    subprocess.run(
                        ["docker", "start", container],
                        check=True,
                        stdout=subprocess.DEVNULL,
                    )
                    for _ in range(100):
                        ready = subprocess.run(
                            ["docker", "exec", container, "pg_isready", "-U", "sysbox"],
                            stdout=subprocess.DEVNULL,
                            stderr=subprocess.DEVNULL,
                        )
                        if ready.returncode == 0:
                            break
                        time.sleep(0.05)
                    else:
                        raise RuntimeError(
                            "fixture database did not recover; probe invalid"
                        )
            finally:
                other.stop()
                other.log.close()
        code, result = self.call("GET", "/v1/runs/" + external_run)
        valid = (
            code == 200
            and isinstance(result, dict)
            and result.get("id") == external_run
        )
        self.note(
            "same_run_after_store_recovers",
            status=code,
            valid=valid,
            run_id=result.get("id") if isinstance(result, dict) else None,
        )
        if not valid:
            raise RuntimeError(
                "original run missing after database recovery; storage-fault probe invalid"
            )
        code, result = self.call("GET", "/v1/runs/" + uncached_run)
        valid = (
            code == 200
            and isinstance(result, dict)
            and result.get("id") == uncached_run
        )
        self.note("uncached_run_after_store_recovers", status=code, valid=valid)
        if not valid:
            raise RuntimeError(
                "uncached run missing after recovery; storage-fault probe invalid"
            )

    def run(self):
        self.start()
        self.require_empty_agents()
        self.agent()
        code, revision = self.call(
            "POST",
            "/v1/revisions",
            {
                "files": {
                    "field.sysbox.hcl": 'resource "sysbox_network" "test" {\n cidr = "10.77.0.0/24"\n}\n'
                }
            },
        )
        assert code == 201, "revision creation failed"
        self.revision = revision["revision"]
        code, a = self.apply("r1-apply")
        self.note("apply_first", status=code, response=a)
        assert code == 202, "apply acceptance failed"
        code, b = self.apply("r1-apply")
        self.note(
            "apply_active_replay",
            status=code,
            same_run=a.get("run_id") == b.get("run_id"),
        )
        code, c = self.complete(a["run_id"])
        self.note("fake_agent_completion", status=code, response=c)
        before = self.call("GET", "/v1/runs/" + a["run_id"])
        code, b = self.apply("r1-apply")
        after = self.call("GET", "/v1/runs/" + b["run_id"])
        self.note(
            "apply_terminal_replay",
            status=code,
            same_run=a["run_id"] == b["run_id"],
            before_status=before[1].get("status"),
            after_status=after[1].get("status"),
        )
        code, _ = self.apply("r1-destroy")
        assert code == 202
        key = "r1:destroy:one"
        code, d = self.call("POST", "/v1/topologies/r1-destroy/destroy", key=key)
        self.note("keyed_destroy_first", status=code, response=d)
        if code != 202:
            return
        with concurrent.futures.ThreadPoolExecutor(max_workers=8) as pool:
            results = list(
                pool.map(
                    lambda _: self.call(
                        "POST", "/v1/topologies/r1-destroy/destroy", key=key
                    ),
                    range(8),
                )
            )
        self.note(
            "destroy_concurrent_replay",
            statuses=[x[0] for x in results],
            unique_run_ids=len({x[1].get("run_id") for x in results}),
            commands=self.commands_for(d["run_id"]),
        )
        code, c = self.call(
            "POST", "/v1/topologies/r1-destroy/destroy?allow_unsafe_state=true", key=key
        )
        self.note("destroy_parameter_conflict", status=code, response=c)
        # Discard an accepted HTTP response: the caller has no stored receipt.
        lost_key = "r1:destroy:lost"
        self.call("POST", "/v1/topologies/r1-destroy/destroy", key=lost_key)
        self.stop()
        self.start()
        self.agent()
        code, restored = self.call("POST", "/v1/topologies/r1-destroy/destroy", key=key)
        self.note(
            "destroy_process_restart",
            status=code,
            same_run=restored.get("run_id") == d["run_id"],
            commands=self.commands_for(d["run_id"]),
        )
        code, lost = self.call(
            "POST", "/v1/topologies/r1-destroy/destroy", key=lost_key
        )
        self.note("destroy_receipt_discarded_restart", status=code, response=lost)
        # No real resources exist: only a fake agent has ever registered.
        code, deleted = self.call("DELETE", "/v1/topologies/r1-destroy?force=true")
        self.note("metadata_delete_with_pending_run", status=code, response=deleted)
        code, replayed = self.call("POST", "/v1/topologies/r1-destroy/destroy", key=key)
        self.note(
            "destroy_replay_after_metadata_delete",
            status=code,
            same_run=replayed.get("run_id") == d["run_id"],
        )
        code, missing = self.call(
            "POST", "/v1/topologies/r1-destroy/destroy", key="r1:destroy:new"
        )
        self.note("new_key_missing_hcl", status=code, response=missing)
        code, replayed_apply = self.apply("r1-apply")
        self.note(
            "apply_active_after_restart",
            status=code,
            same_run=replayed_apply.get("run_id") == a["run_id"],
        )
        code, missing_run = self.call("GET", "/v1/runs/r1-nonexistent")
        self.note("unknown_run", status=code, response=missing_run)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--binary", required=True)
    p.add_argument(
        "--confirm-disposable",
        action="store_true",
        required=True,
        help="Confirm the database is empty and exclusively owned by this probe",
    )
    p.add_argument(
        "--disposable-database-env",
        required=True,
        help="Name of env var pointing only to an empty disposable DB",
    )
    p.add_argument("--output", required=True)
    p.add_argument(
        "--fault-database-container",
        help="Optional disposable PostgreSQL container labelled cyberfield.r1=true; stopped/restarted for fault injection",
    )
    args = p.parse_args()
    database = os.environ[args.disposable_database_env]
    endpoint = urlsplit(database)
    if endpoint.scheme not in ("postgres", "postgresql") or endpoint.hostname not in (
        "localhost",
        "127.0.0.1",
    ):
        raise RuntimeError("probe requires a localhost PostgreSQL fixture URL")
    if set(parse_qs(endpoint.query)) - {"sslmode", "connect_timeout"}:
        raise RuntimeError(
            "unsupported database URL options; endpoint overrides are forbidden"
        )
    directory = Path(tempfile.mkdtemp(prefix="cyberfield-r1-sysbox-"))
    probe = Probe(str(Path(args.binary).resolve()), database, directory)
    try:
        probe.run()
        if args.fault_database_container:
            probe.storage_fault(args.fault_database_container)
    finally:
        probe.stop()
        probe.log.close()
        Path(args.output).write_text(
            json.dumps(
                {
                    "artifact_dir": str(directory),
                    "agent": "non-executing protocol fixture; initially empty agent registry required",
                    "observations": probe.events,
                },
                indent=2,
            )
            + "\n"
        )
        Path(args.output).chmod(0o600)
        print("artifacts:", directory)


if __name__ == "__main__":
    main()
