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


def credential(admin, campaign, service, scope):
    return admin.post("/v1/credentials", {"name": service, "service": service, "campaign_id": campaign,
        "scopes": [scope], "expires_at": (datetime.now(timezone.utc) + timedelta(hours=8)).isoformat()})["token"]


@contextmanager
def detection_stack(admin, endpoints, campaign, diagnostics):
    publisher = "e2e-detection-" + secrets.token_hex(5)
    admin.post(f"/v1/campaigns/{campaign}/b-score/config", {"publisher": publisher,
        "accept_until": (datetime.now(timezone.utc) + timedelta(hours=8)).isoformat()})
    with tempfile.TemporaryDirectory(prefix="sysfield-detection-secrets-") as raw:
        directory = Path(raw)
        directory.chmod(0o750)
        query_token = secrets.token_hex(32)
        tokens = {"analysis": credential(admin, campaign, "e2e-detection", "analysis:observations:read"),
                  "publisher": credential(admin, campaign, publisher, "scoring:adjustment:write"),
                  "query": query_token, "cursor": secrets.token_hex(32),
                  "admin-session": next(cookie.value for cookie in admin.transport.cookie_jar() if cookie.name == "sysfield_session")}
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
            "DETECTION_INTERVAL": "2", "BSCORE_INTERVAL": "3"}
        command = ["docker", "compose", "-p", project, "-f", str(ROOT / "deploy/detection/compose.yaml"), "--profile", "scoring"]
        def compose(*args):
            return subprocess.run([*command, *args], env=environment, cwd=ROOT,
                                  capture_output=True, text=True, timeout=600, check=True)
        diagnostics.mkdir(parents=True, exist_ok=True)
        client = Client(f"http://127.0.0.1:{port}", {"Authorization": "Bearer " + query_token})
        try:
            compose("build", "detection")
            compose("up", "-d", "--pull", "never")
            def ready():
                try:
                    return client.get("/healthz")
                except OSError:
                    return None
            wait_until("detection container", ready, timeout=90, interval=2)
            yield client, compose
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


def save_run_record(directory, frames, alerts, environments):
    """Keep each environment's events, the alerts the service produced and an index of who owned what.

    The stack is destroyed after the run, so this is the only way to compare a
    trajectory with its alerts later. Events are projected to what the rules read
    and everything is passed through ``sanitize`` (flags, tokens and keys).
    """
    directory = Path(directory)
    (directory / "environments").mkdir(parents=True, exist_ok=True)
    def write(path, value):
        path.write_text(sanitize(json.dumps(value, indent=1, ensure_ascii=False, sort_keys=True)))
    for (assignment, generation), environment_frames in frames.items():
        events = [event["event"] for event in environment_frames if isinstance(event.get("event"), dict)]
        kinds = Counter(next(iter(set(event) - {"time"}), "unknown") for event in events)
        write(directory / "environments" / f"{assignment}-g{generation}.json",
              {"assignment_id": assignment, "generation": generation, "event_kinds": dict(kinds),
               "events": [kept for kept in map(project_event, events) if kept]})
    write(directory / "alerts.json", {f"{assignment}/g{generation}": rows for (assignment, generation), rows in alerts.items()})
    write(directory / "index.json", environments)
