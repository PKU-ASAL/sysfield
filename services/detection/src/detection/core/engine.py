from datetime import datetime, timezone
from functools import lru_cache
from pathlib import Path
import re

from .events import digest, timestamp
from .rules.business_rules import analyze_log_events, event_time, _uri
from .rules.telemetry_window import WindowState
from .rules.telemetry_rules import _command, _socket, load_policy, _allowlisted_command, _expected_flag_read


@lru_cache(maxsize=1)
def command_rules():
    policy = load_policy()
    return (policy, {name: re.compile(rule["pattern"], re.IGNORECASE) for name, rule in policy["command_rules"].items()},
            [re.compile(pattern, re.IGNORECASE) for pattern in policy["expected_flag_read_patterns"]])


def policy():
    """The telemetry rule policy (window length, thresholds, patterns)."""
    return command_rules()[0]


def window_seconds():
    return policy()["command_windows"]["window_seconds"]


def relevant_command(event):
    command = _command(event)
    if command is None:
        return False
    process = command[0]
    text = f"{process['binary']} {process['arguments']}".strip()
    policy, rules, expected = command_rules()
    if _allowlisted_command(text, policy["allowlist"]["exact_or_substring"]):
        return False
    return any(pattern.search(text) and not (name == "sensitive_access" and _expected_flag_read(text, expected))
               for name, pattern in rules.items())


def rule_version():
    root = Path(__file__).parent / "rules"
    files = {path.name: path.read_text() for path in sorted(root.iterdir()) if path.suffix in (".py", ".json")}
    files["engine.py"] = Path(__file__).read_text()
    return digest(files)


def window_for(event):
    record = event.get("record", event)
    if relevant_command(event) or _socket(event):
        stamp = timestamp(event["time"])
        length = window_seconds()
        return f"telemetry:{int(stamp.timestamp()) // length * length}"
    stamp = event_time(event, record, occurrence_only=True)
    if stamp is None:
        raise ValueError("invalid occurrence time")
    if isinstance(record.get("honeypot"), dict):
        native = record["honeypot"]
        return "honeypot:" + digest([native.get("node"), native.get("source_ip")])
    if _uri(record) or record.get("category") or record.get("alert_type"):
        return f"business:{int(stamp.timestamp()) // 30 * 30}"
    return None


def telemetry_state(window, data=None):
    """The mergeable aggregate of one telemetry window, new or restored from ``data``."""
    if data is not None:
        return WindowState.from_json(data, policy())
    return WindowState(int(window.split(":", 1)[1]), policy())


def detect(scope, window, records, version):
    """Alerts of a business or honeypot window, recomputed from all of its events."""
    result = analyze_log_events(
        ((event["event_id"], event, event.get("record", event),
          event_time(event, event.get("record", event), occurrence_only=True)) for event in records),
        honeypot_window_seconds=30)
    return decorate(scope, version, result["alerts"])


def decorate(scope, version, raw_alerts):
    """Bind rule output to one environment generation and rule version."""
    alerts = []
    for alert in raw_alerts:
        start = int(alert["window_id"].rsplit(":", 1)[1])
        alerts.append({**alert, **scope, "id": digest([scope, version, alert["id"]]),
                       "dedup_key": digest([scope, alert["dedup_key"]]),
                       "rule_version": version,
                       "start_at": datetime.fromtimestamp(start, timezone.utc).isoformat(),
                       "end_at": datetime.fromtimestamp(start + alert["window_seconds"], timezone.utc).isoformat()})
    return alerts
