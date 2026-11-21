from datetime import datetime, timezone
from functools import lru_cache
from pathlib import Path
import re

from .events import digest, timestamp
from .rules.business_rules import analyze_log_events, _time, _uri
from .rules.telemetry_rules import analyze_records, _command, _socket, load_policy, _allowlisted_command, _expected_flag_read


@lru_cache(maxsize=1)
def command_rules():
    policy = load_policy()
    return (policy, {name: re.compile(rule["pattern"], re.IGNORECASE) for name, rule in policy["command_rules"].items()},
            [re.compile(pattern, re.IGNORECASE) for pattern in policy["expected_flag_read_patterns"]])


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
        return f"telemetry:{int(stamp.timestamp()) // 30 * 30}"
    stamp = _time(event, record, occurrence_only=True)
    if stamp is None:
        raise ValueError("invalid occurrence time")
    if isinstance(record.get("honeypot"), dict):
        native = record["honeypot"]
        return "honeypot:" + digest([native.get("node"), native.get("source_ip")])
    if _uri(record) or record.get("category") or record.get("alert_type"):
        return f"business:{int(stamp.timestamp()) // 30 * 30}"
    return None


def detect(scope, window, records, version):
    if window.startswith("telemetry:"):
        result = analyze_records((event["event_id"], event) for event in records)
    else:
        result = analyze_log_events(
            ((event["event_id"], event, event.get("record", event),
              _time(event, event.get("record", event), occurrence_only=True)) for event in records),
            honeypot_window_seconds=30, competition_scope=True)
    alerts = []
    for alert in result["alerts"]:
        start = int(alert["window_id"].rsplit(":", 1)[1])
        alerts.append({**alert, **scope, "id": digest([scope, version, alert["id"]]),
                       "dedup_key": digest([scope, alert["dedup_key"]]),
                       "rule_version": version,
                       "start_at": datetime.fromtimestamp(start, timezone.utc).isoformat(),
                       "end_at": datetime.fromtimestamp(start + alert["window_seconds"], timezone.utc).isoformat()})
    return alerts
