import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
from collections import Counter
from contextlib import contextmanager
from datetime import datetime, timedelta, timezone

from scripts.blue_team.detection_bscore import Client
from tests.e2e.harness.report import sanitize
from tests.e2e.harness.wait import wait_until

ROOT = Path(__file__).resolve().parents[3]


# The service profiles of docs/ongoing/service-identity.md: one identity per workload.
DETECTION_PROFILE = ("detection", ["analysis:observations:read"])
SCORER_PROFILE = ("scorer", ["scoring:read", "scoring:adjustment:write"])


def credential(admin, campaign, profile):
    service, scopes = profile
    return admin.post("/v1/credentials", {"name": service, "service": service, "campaign_id": campaign,
        "scopes": scopes, "expires_at": (datetime.now(timezone.utc) + timedelta(hours=8)).isoformat()})["token"]


def status(base, path, token, method="GET"):
    """HTTP status of one authenticated request, without raising on 4xx."""
    from urllib.error import HTTPError
    from urllib.request import Request, urlopen
    request = Request(base + path, method=method, headers={"Authorization": "Bearer " + token})
    try:
        with urlopen(request, timeout=30) as response:
            return response.status, response.read()
    except HTTPError as error:
        return error.code, error.read()


def assert_service_boundaries(base, campaign, assignment, tokens):
    """What each service credential may read on the real platform (the authorization matrix, end to end)."""
    scorer, detection = tokens["scorer-platform-token"], tokens["detection-platform-token"]
    targets = f"/v1/campaigns/{campaign}/b-score/targets?limit=1"
    snapshot = f"/v1/b-score/snapshot?campaign_id={campaign}&limit=1"
    runtime = f"/v1/assignments/{assignment}/runtime"
    for path in (targets, snapshot, runtime):
        code, _ = status(base, path, scorer)
        assert code == 200, f"scoring:read must read {path}, got {code}"
        code, _ = status(base, path, detection)
        assert code == 403, f"an analysis-only credential must not read {path}, got {code}"
    code, body = status(base, runtime, scorer)
    view = json.loads(body)
    assert view["assignment_id"] == assignment and view["generations"], view
    assert all(isinstance(item.get("has_runtime"), bool) for item in view["generations"]), view
    leaked = {"worker", "topology", "operation", "placed_at"} & {key for item in view["generations"] for key in item}
    assert not leaked and "reset" not in view, f"the service view must not expose {sorted(leaked)}"
    code, _ = status(base, "/v1/campaigns/e2e-other-campaign/b-score/targets?limit=1", scorer)
    assert code == 403, f"scoring:read is bound to its own campaign, got {code}"
    code, _ = status(base, "/v1/scoring-adjustments", detection, method="POST")
    assert code in (400, 401, 403), f"an analysis-only credential must not publish, got {code}"


@contextmanager
def detection_stack(admin, endpoints, campaign, diagnostics):
    admin.post(f"/v1/campaigns/{campaign}/b-score/config", {"publisher": SCORER_PROFILE[0],
        "accept_until": (datetime.now(timezone.utc) + timedelta(hours=8)).isoformat()})
    with tempfile.TemporaryDirectory(prefix="sysfield-detection-secrets-") as raw:
        directory = Path(raw)
        directory.chmod(0o750)
        query_token = secrets.token_hex(32)
        tokens = {"detection-platform-token": credential(admin, campaign, DETECTION_PROFILE),
                  "scorer-platform-token": credential(admin, campaign, SCORER_PROFILE),
                  "detection-api-token": query_token, "detection-cursor-key": secrets.token_hex(32)}
        for name, token in tokens.items():
            path = directory / name
            path.write_text(token)
            path.chmod(0o640)
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 0))
            port = listener.getsockname()[1]
        project = "detection-e2e-" + secrets.token_hex(5)
        environment = {**os.environ, "DETECTION_CAMPAIGN": campaign, "DETECTION_UID": "10001", "DETECTION_GID": str(os.getgid()),
            "DETECTION_PLATFORM_URL": endpoints.web.replace("127.0.0.1", "host.docker.internal"),
            "DETECTION_GATEWAY_URL": endpoints.web.replace("127.0.0.1", "host.docker.internal"),
            "DETECTION_SECRET_DIR": raw, "DETECTION_HOST_PORT": str(port),
            "DETECTION_INTERVAL": "2", "BSCORE_INTERVAL": "3", "BSCORE_MODE": "publish"}
        command = ["docker", "compose", "-p", project, "-f", str(ROOT / "deploy/detection/compose.yaml"), "--profile", "scoring"]
        def compose(*args):
            return subprocess.run([*command, *args], env=environment, cwd=ROOT,
                                  capture_output=True, text=True, timeout=600, check=True)
        diagnostics.mkdir(parents=True, exist_ok=True)
        client = Client(f"http://127.0.0.1:{port}", query_token)
        try:
            compose("build", "detection")
            compose("up", "-d", "--pull", "never")
            def ready():
                try:
                    return client.get("/healthz")
                except OSError:
                    return None
            wait_until("detection container", ready, timeout=90, interval=2)
            yield client, compose, tokens
        finally:
            try:
                (diagnostics / "services.log").write_text(sanitize(compose("logs", "--no-color").stdout))
                try:
                    (diagnostics / "sources.json").write_text(json.dumps(client.get("/v1/sources"), indent=2))
                except OSError:
                    pass
                compose("stop")
            finally:
                compose("down", "-v", "--remove-orphans")


def alerts_for(client, campaign, assignment, generation):
    from urllib.parse import urlencode
    query = {"campaign_id": campaign, "assignment_id": assignment, "generation": generation, "limit": 1000}
    rows = []
    while True:
        page = client.get("/v1/alerts?" + urlencode(query))
        rows.extend(page["alerts"])
        if not page["has_more"]:
            return rows
        query["after"] = page["next_cursor"]


def project_event(event):
    """What the telemetry rules read from one canonical event, or None for hooks they ignore."""
    if "process_exec" in event:
        process, kind, extra = event["process_exec"].get("process", {}), "process_exec", {}
    elif event.get("process_kprobe", {}).get("function_name") == "tcp_connect":
        kprobe = event["process_kprobe"]
        process, kind = kprobe.get("process", {}), "tcp_connect"
        sock = next((arg["sock_arg"] for arg in kprobe.get("args", []) if isinstance(arg, dict) and "sock_arg" in arg), {})
        extra = {"daddr": sock.get("daddr"), "dport": sock.get("dport")}
    else:
        return None
    return {"time": event.get("time"), "kind": kind, "binary": process.get("binary"),
            "arguments": process.get("arguments"), "docker": process.get("docker"),
            "exec_id": process.get("exec_id"), **extra}


def _write_sanitized(path, value):
    path.write_text(sanitize(json.dumps(value, indent=1, ensure_ascii=False, sort_keys=True)))


def save_environment_record(directory, assignment, generation, frames):
    """Keep one environment generation's events, projected to what the rules read and sanitized.

    Call it once per generation right after that generation is exported: an export holds every event as
    parsed Python objects, many times the size of the archive, and keeping all generations at once can
    exhaust the host (the 2026-11-22 detection run swapped itself to a standstill at this step).
    """
    directory = Path(directory)
    (directory / "environments").mkdir(parents=True, exist_ok=True)
    events = [event["event"] for event in frames if isinstance(event.get("event"), dict)]
    kinds = Counter(next(iter(set(event) - {"time"}), "unknown") for event in events)
    _write_sanitized(directory / "environments" / f"{assignment}-g{generation}.json",
                     {"assignment_id": assignment, "generation": generation, "event_kinds": dict(kinds),
                      "events": [kept for kept in map(project_event, events) if kept]})


def save_run_summary(directory, alerts, environments):
    """Keep the alerts the service produced and an index of who owned what."""
    directory = Path(directory)
    directory.mkdir(parents=True, exist_ok=True)
    _write_sanitized(directory / "alerts.json",
                     {f"{assignment}/g{generation}": rows for (assignment, generation), rows in alerts.items()})
    _write_sanitized(directory / "index.json", environments)


def save_run_record(directory, frames, alerts, environments):
    """Keep each environment's events, the alerts the service produced and an index of who owned what.

    The stack is destroyed after the run, so this is the only way to compare a
    trajectory with its alerts later. Prefer ``save_environment_record`` per generation for large runs.
    """
    for (assignment, generation), environment_frames in frames.items():
        save_environment_record(directory, assignment, generation, environment_frames)
    save_run_summary(directory, alerts, environments)


@contextmanager
def sample_host_pressure(path, interval=15.0, proc="/proc"):
    """Append memory, swap and pressure-stall figures to ``path`` while a run is in progress.

    A real-stack run that times out at random places is usually the host stalling; without these figures
    there is no way to tell that from a product fault afterwards.
    """
    import threading
    import time as clock
    stop = threading.Event()
    root = Path(proc)

    def read(name):
        try:
            return (root / name).read_text().strip()
        except OSError:
            return "unavailable"

    def meminfo():
        fields = {}
        for line in read("meminfo").splitlines():
            key, _, value = line.partition(":")
            if key in ("MemAvailable", "SwapTotal", "SwapFree"):
                fields[key] = value.strip()
        return fields

    def run():
        with open(path, "a") as out:
            while not stop.is_set():
                out.write(json.dumps({"at": datetime.now(timezone.utc).isoformat(), "meminfo": meminfo(),
                                      "loadavg": read("loadavg"), "memory_pressure": read("pressure/memory"),
                                      "io_pressure": read("pressure/io")}) + "\n")
                out.flush()
                stop.wait(interval)

    thread = threading.Thread(target=run, name="host-pressure", daemon=True)
    thread.start()
    try:
        yield
    finally:
        stop.set()
        thread.join(timeout=interval + 5)
