import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
from collections import Counter
from contextlib import contextmanager
from datetime import datetime, timedelta, timezone

from scripts.blue_team.detection_bscore import Client
from tests.e2e.harness.report import sanitize
from tests.e2e.harness.wait import wait_until

ROOT = Path(__file__).resolve().parents[3]


def expected_bps(alerts):
    weights = {"low": 1, "medium": 2, "high": 3, "critical": 5}
    counts = Counter()
    identities = set()
    for alert in alerts:
        identity = (alert["source"], alert["category"], alert["dedup_key"])
        if identity in identities:
            continue
        identities.add(identity)
        counts[alert["category"]] += weights[alert["severity"]] if alert["category"] == "behavior" else 1
    tiers = {"scan": [(3, 500), (10, 700), (25, 1000)], "poc": [(3, 300), (8, 700), (15, 1000)],
             "honeypot": [(1, 500), (3, 1000), (5, 1500)], "behavior": [(10, 500), (50, 1000), (100, 2000), (150, 2500)]}
    deductions = {category: max([0, *[bps for threshold, bps in thresholds if counts[category] >= threshold]])
                  for category, thresholds in tiers.items()}
    return min(6000, min(3500, deductions["scan"] + deductions["poc"] + deductions["honeypot"]) + deductions["behavior"])


# The service profiles in deploy/detector/README.md: one identity per workload.
DETECTION_PROFILE = ("detector", ["analysis:observations:read"])
SCORER_PROFILE = ("scorer", ["scoring:read", "scoring:adjustment:write"])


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
    scorer, detection = tokens["scorer-platform-token"], tokens["detector-platform-token"]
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
def detection_stack(admin, endpoints, campaign, diagnostics, main_compose, *, defer_publish=False):
    """The campaign's detector and scorer, brought up the way an operator does it.

    `sysfield detector up` issues the two credentials through the one-shot command and starts the pair in
    preview; `publish` is then the confirmed switch. Nothing here talks to the credential API directly.
    """
    sys.path.insert(0, str(ROOT / "scripts"))
    import detector
    admin.post(f"/v1/campaigns/{campaign}/b-score/config", {"publisher": SCORER_PROFILE[0],
        "accept_until": (datetime.now(timezone.utc) + timedelta(hours=8)).isoformat()})
    admin_id = admin.get("/auth/session")["user"]["id"]
    image = "sysfield-detector:e2e-" + secrets.token_hex(4)
    platform = endpoints.web.replace("127.0.0.1", "host.docker.internal")
    messages = []
    with tempfile.TemporaryDirectory(prefix="sysfield-detector-") as raw:
        lay = detector.layout("e2e" + secrets.token_hex(3), Path(raw), campaign, root=Path(raw) / "detector")
        diagnostics.mkdir(parents=True, exist_ok=True)

        def compose(*args):
            return subprocess.run(lay.compose(*args), cwd=ROOT, capture_output=True, text=True, timeout=600, check=True)

        client = None
        try:
            detector.up(lay, main_compose, admin=admin_id, image=image, platform_url=platform, gateway_url=platform,
                        days=1, build=True, interval="2", scorer_interval="3", out=messages.append)
            env = detector.parse_env(lay.env.read_text())
            assert env["BSCORE_MODE"] == "preview", "up must start the scorer in preview"
            tokens = {name: (lay.secrets / name).read_text().strip()
                      for name in ("detector-platform-token", "scorer-platform-token", "detector-api-token", "detector-cursor-key")}
            port = int(env["DETECTOR_HOST_PORT"])
            client = Client(f"http://127.0.0.1:{port}", tokens["detector-api-token"])

            refusal = ["never tried"]

            def published():
                try:
                    detector.publish(lay, confirm=campaign, out=messages.append)
                    return True
                except ValueError as error:
                    refusal[0] = str(error)
                    return None

            def publish_when_ready():
                try:
                    wait_until("scorer report passes the publish gate", published, timeout=240, interval=5)
                except Exception as error:
                    raise AssertionError(f"`detector publish` stayed refused: {refusal[0]}") from error
                assert detector.parse_env(lay.env.read_text())["BSCORE_MODE"] == "publish"

            # A caller that cannot publish yet (a team still waits for a worker) does it later through this.
            compose.publish = publish_when_ready
            if not defer_publish:
                publish_when_ready()
            yield client, compose, tokens
        finally:
            def keep(name, producer):
                """Every artifact is attempted on its own and says why when it could not be taken: an empty file that
                hides a failed capture cost a whole run its diagnosis (2026-11-24, the scorer's ValueError)."""
                try:
                    text = producer()
                except Exception as error:  # noqa: BLE001
                    text = f"[could not capture: {type(error).__name__}: {error}]"
                try:
                    (diagnostics / name).write_text(sanitize(text if text.strip() else "[captured, but empty]"))
                except OSError:
                    pass

            def container_log(*services):
                done = subprocess.run(lay.compose("logs", "--no-color", "--timestamps", "--tail", "400", *services), cwd=ROOT,
                                      capture_output=True, text=True, timeout=120)
                return done.stdout + (f"\n[stderr]\n{done.stderr}" if done.stderr.strip() else "")

            keep("services.log", lambda: container_log())
            keep("detector.log", lambda: container_log("detector"))
            keep("scorer.log", lambda: container_log("scorer"))
            # The report is where the scorer says which target failed and why (the message, not only its type).
            keep("scorer-report.json", lambda: json.dumps(detector.read_report(lay), indent=2))
            keep("scorer-files.txt", lambda: subprocess.run(lay.compose("exec", "-T", "scorer", "sh", "-c", "ls -l /data | tail -20"),
                                                            cwd=ROOT, capture_output=True, text=True, timeout=60).stdout)
            if client is not None:
                keep("sources.json", lambda: json.dumps(client.get("/v1/sources"), indent=2))
            keep("detector-cli.log", lambda: "\n".join(messages))
            if lay.env.exists():
                detector.down(lay, purge_state=True, out=messages.append)
            subprocess.run(["docker", "rmi", "-f", image], capture_output=True, text=True)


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

    ``frames`` may be a one-shot stream: each frame is projected as it arrives and the raw frame is
    dropped, so the memory used is the projected events (a few hundred bytes each), not the export (many
    times the archive's size). Holding raw exports exhausted the host twice (2026-11-22 and -23).
    """
    directory = Path(directory)
    (directory / "environments").mkdir(parents=True, exist_ok=True)
    kinds = Counter()
    kept = []
    for frame in frames:
        event = frame.get("event")
        if not isinstance(event, dict):
            continue
        kinds[next(iter(set(event) - {"time"}), "unknown")] += 1
        projected = project_event(event)
        if projected:
            kept.append(projected)
    _write_sanitized(directory / "environments" / f"{assignment}-g{generation}.json",
                     {"assignment_id": assignment, "generation": generation, "event_kinds": dict(kinds),
                      "events": kept})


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

    def own_rss():
        for line in read("self/status").splitlines():
            if line.startswith("VmRSS:"):
                return line.partition(":")[2].strip()
        return "unavailable"

    def run():
        with open(path, "a") as out:
            while not stop.is_set():
                out.write(json.dumps({"at": datetime.now(timezone.utc).isoformat(), "meminfo": meminfo(), "test_process_rss": own_rss(),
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


def restart_problems(before_sources, before_alerts, sources, alerts):
    """What went wrong with detection after the platform's gateway restarted (empty when it recovered).

    The gateway signs the export cursors the detection service stores; a restart must neither strand them
    (a source stuck in an error) nor lose or shrink alerts. Sources and alerts are keyed by
    ``(assignment_id, generation)``; ``alerts`` map alert id -> occurrence count. A sealed source is not
    polled any more, so only its error is judged; every other source has to have been consumed again.
    """
    from datetime import datetime
    problems = []
    for identity, was in sorted(before_sources.items()):
        row = sources.get(identity)
        label = "/".join(map(str, identity))
        if row is None:
            problems.append(f"{label}: source disappeared")
            continue
        if row.get("error") not in (None, "catching_up"):
            problems.append(f"{label}: error {row['error']}")
        elif row.get("state") != "sealed" and not (
                row.get("updated_at") and was.get("updated_at")
                and datetime.fromisoformat(row["updated_at"]) > datetime.fromisoformat(was["updated_at"])):
            problems.append(f"{label}: not consumed again")
    for identity, counts in sorted(before_alerts.items()):
        now = alerts.get(identity, {})
        label = "/".join(map(str, identity))
        lost = sorted(set(counts) - set(now))
        shrunk = sorted(alert for alert in counts if alert in now and now[alert] < counts[alert])
        if lost:
            problems.append(f"{label}: {len(lost)} alert(s) lost")
        if shrunk:
            problems.append(f"{label}: {len(shrunk)} alert count(s) decreased")
    return problems


# How long a violated invariant has to persist before it fails the run. Each is a state that must
# *settle*; a transient value while the system is moving is normal, a stuck one is the defect.
# no_alert: one environment of a real run (2026-11-23) showed no alert for 160.7 s after its award, so 180 s left
# too little margin; the first real run is the only measurement behind these numbers.
LIVE_GRACE = {"source_error": 30.0, "b_board": 30.0, "b_pending": 180.0, "no_alert": 300.0, "b_unscored": 90.0}
ALERT_STABLE_FOR = 30.0


class LiveInvariants:
    """Invariants that hold at any moment of a competition, judged while teams are still playing.

    ``observe`` takes one reading (detection sources, alerts per generation, the B board) and returns
    the violations that have now persisted longer than their grace. Nothing here waits for the teams
    to finish, so a broken link surfaces at the first reading that shows it.
    """

    def __init__(self, clock=None):
        import time
        self.clock = clock or time.monotonic
        self._since = {}
        self._stable = {}
        self._award_seen = {}
        self.latency = {}
        self.violations = []

    def observe(self, sources, alerts, b_board):
        now = self.clock()
        found = {}
        by_assignment = {}
        for (assignment, generation), row in sources.items():
            by_assignment.setdefault(assignment, []).append((generation, row))
            if row.get("error") not in (None, "catching_up"):
                found[("source_error", assignment, generation)] = f"source error {row['error']}"
        for target in (b_board or {}).get("targets", []):
            assignment = target["assignment_id"]
            merged = [alert for (aid, _), rows in alerts.items() if aid == assignment for alert in rows]
            awards = target.get("awards") or []
            bps = target["applied_basis_points"]
            if sum(a["net_score"] for a in awards) != sum((a["base_score"] * (10000 - bps) + 5000) // 10000 for a in awards):
                found[("b_board", assignment)] = f"net score does not follow applied {bps} bps"
            if target["status"] == "pending" or target["accepted_version"] != target["applied_version"]:
                found[("b_pending", assignment)] = (f"accepted {target['accepted_version']} not applied "
                                                    f"{target['applied_version']} ({target['status']})")
            if awards:
                self._award_seen.setdefault(assignment, now)
                if merged:
                    self.latency.setdefault(assignment, round(now - self._award_seen[assignment], 1))
                else:
                    found[("no_alert", assignment)] = "an award exists but detection holds no alert"
            signature = frozenset((a["id"], a["occurrence_count"], a["severity"]) for a in merged)
            previous = self._stable.get(assignment)
            if previous is None or previous[0] != signature:
                self._stable[assignment] = (signature, now)
            elif (merged and now - previous[1] >= ALERT_STABLE_FOR and bps != expected_bps(merged)
                  and not any(row.get("error") for _, row in by_assignment.get(assignment, []))):
                found[("b_unscored", assignment)] = f"alerts settled to {expected_bps(merged)} bps but {bps} is applied"
        for standing in (b_board or {}).get("standings", []):
            net = sum(a["net_score"] for t in b_board["targets"] if t["team_id"] == standing["team_id"] for a in t.get("awards") or [])
            if net != standing["score"]:
                found[("b_board", standing["team_id"])] = f"standing {standing['score']} is not the sum of award nets {net}"
        for key in [key for key in self._since if key not in found]:
            del self._since[key]
        confirmed = []
        for key, message in found.items():
            first = self._since.setdefault(key, now)
            if now - first >= LIVE_GRACE[key[0]]:
                confirmed.append(f"{key[0]} {'/'.join(map(str, key[1:]))}: {message} (for {now - first:.0f}s)")
        new = [item for item in confirmed if item not in self.violations]
        self.violations.extend(new)
        return new


@contextmanager
def watch_live(invariants, read, path, interval=10.0):
    """Poll ``read()`` -> (sources, alerts, b_board) in a thread, judge it and log a timeline to ``path``.

    Yields a ``check()`` that raises AssertionError once an invariant has been violated for longer
    than its grace; call it from the main thread between waits. A failed read is skipped, not judged.
    """
    import threading
    stop = threading.Event()
    failures = []

    def run():
        with open(path, "a") as out:
            while not stop.is_set():
                try:
                    sources, alerts, board = read()
                except Exception as error:  # noqa: BLE001 - the next reading decides
                    out.write(json.dumps({"at": datetime.now(timezone.utc).isoformat(), "read_failed": type(error).__name__}) + "\n")
                else:
                    failures.extend(invariants.observe(sources, alerts, board))
                    out.write(json.dumps({"at": datetime.now(timezone.utc).isoformat(),
                        "sources": dict(Counter(row.get("state") for row in sources.values())),
                        "alerts": {f"{a}/g{g}": len(rows) for (a, g), rows in alerts.items() if rows},
                        "applied_bps": {t["assignment_id"]: t["applied_basis_points"] for t in (board or {}).get("targets", [])},
                        "violations": failures}) + "\n")
                out.flush()
                stop.wait(interval)

    thread = threading.Thread(target=run, name="live-invariants", daemon=True)
    thread.start()

    def check():
        if failures:
            raise AssertionError("live invariant violated while teams were playing: " + "; ".join(failures))
    try:
        yield check
    finally:
        stop.set()
        thread.join(timeout=interval + 5)
