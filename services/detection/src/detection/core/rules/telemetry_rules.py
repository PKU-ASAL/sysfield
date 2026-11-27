#!/usr/bin/env python3
"""Deterministic, telemetry-only behavior alerts.

The model-backed command agent remains the richer command-level analyst. This
module is the low-latency control path: it emits compact incident/window alerts
from blue-team telemetry without reading red-team sessions.
"""

from __future__ import annotations

import argparse
import gzip
import hashlib
import json
import re
from collections import defaultdict
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Callable, Iterable


POLICY = Path(__file__).with_name("telemetry-rule-policy.v1.json")
SCHEMA = "sysfield.blue-telemetry-alerts.v1"
SEVERITY_RANK = {"low": 0, "medium": 1, "high": 2, "critical": 3}
ExpectedFlag = tuple[list[re.Pattern[str]], list[re.Pattern[str]], list[dict[str, str]]]
HIGH_SIGNAL = re.compile(
    r"(?i)(/dev/tcp|\b(?:nmap|masscan|zmap|socat|ncat)\b|(?:scan|sweep)\.(?:py|sh)"
    r"|/flag\b|web-flag|/etc/shadow|/root/\.ssh|authorized_keys|bash_history"
    r"|\b(?:base64|openssl\s+enc|crontab|systemctl\s+(?:enable|start))\b)"
)


def _digest(value: object) -> str:
    return hashlib.sha256(json.dumps(value, sort_keys=True, ensure_ascii=False).encode()).hexdigest()


def load_policy(path: Path = POLICY) -> dict[str, Any]:
    policy = json.loads(path.read_text())
    if policy.get("schema") != "sysfield.blue-telemetry-rule-policy.v1":
        raise ValueError("invalid telemetry rule policy schema")
    network = policy.get("network_fanout", {})
    if (not isinstance(network.get("window_seconds"), int) or network["window_seconds"] <= 0
            or not isinstance(network.get("scoring_window_seconds"), int)
            or network["scoring_window_seconds"] <= 0
            or network["scoring_window_seconds"] % network["window_seconds"] != 0
            or not isinstance(network.get("distinct_target_ports"), list)
            or not network["distinct_target_ports"]):
        raise ValueError("invalid network fanout policy")
    previous = 0
    for threshold in network["distinct_target_ports"]:
        if (not isinstance(threshold, dict) or set(threshold) != {"min", "severity"}
                or not isinstance(threshold["min"], int) or threshold["min"] <= previous
                or threshold["severity"] not in SEVERITY_RANK):
            raise ValueError("network fanout thresholds must be increasing")
        previous = threshold["min"]
    windows = policy.get("command_windows", {})
    if not isinstance(windows.get("window_seconds"), int) or windows["window_seconds"] <= 0:
        raise ValueError("invalid command window policy")
    if windows["window_seconds"] != network["scoring_window_seconds"]:
        raise ValueError("command and network scoring windows must have the same length")
    rules = policy.get("command_rules")
    if not isinstance(rules, dict) or not rules:
        raise ValueError("command_rules must be non-empty")
    for rule_id, rule in rules.items():
        if (not isinstance(rule, dict) or set(rule) != {"severity", "pattern"}
                or rule["severity"] not in SEVERITY_RANK or not isinstance(rule["pattern"], str)):
            raise ValueError(f"invalid command rule: {rule_id}")
        re.compile(rule["pattern"])
    flag_patterns = policy.get("expected_flag_read_patterns")
    if not isinstance(flag_patterns, list) or any(not isinstance(pattern, str) or not pattern for pattern in flag_patterns):
        raise ValueError("expected_flag_read_patterns must contain strings")
    for pattern in flag_patterns:
        re.compile(pattern)
    provision = policy.get("expected_flag_provision_patterns")
    if not isinstance(provision, list) or any(not isinstance(pattern, str) or not pattern for pattern in provision):
        raise ValueError("expected_flag_provision_patterns must contain strings")
    for pattern in provision:
        re.compile(pattern)
    initializations = policy.get("expected_flag_initializations", [])
    fields = {"node", "binary", "arguments", "parent_binary", "parent_arguments"}
    if not isinstance(initializations, list) or any(
        not isinstance(entry, dict) or entry.keys() != fields
        or any(not isinstance(value, str) or not value.strip() for value in entry.values())
        for entry in initializations
    ):
        raise ValueError("invalid expected_flag_initializations")
    allowlist = policy.get("allowlist", {}).get("exact_or_substring")
    if not isinstance(allowlist, list) or any(not isinstance(item, str) or not item for item in allowlist):
        raise ValueError("allowlist must contain strings")
    return policy


def _parse_time(value: object) -> datetime | None:
    if not isinstance(value, str):
        return None
    try:
        parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
    except ValueError:
        return None
    return parsed if parsed.tzinfo else None


def _export_payload(event: dict[str, Any]) -> dict[str, Any]:
    """Unwrap one gateway observation-export frame while retaining its identity."""
    value = event.get("event") if event.get("type") == "event" else None
    if not isinstance(value, dict):
        return event
    payload = dict(value)
    for key in ("event_id", "sequence", "offset", "campaign_id", "assignment_id", "generation", "attribution"):
        if key not in payload and event.get(key) not in (None, ""):
            payload[key] = event[key]
    return payload


def _read_events(path: Path) -> Iterable[tuple[int, dict[str, Any]]]:
    opener = gzip.open if path.suffix == ".gz" else open
    with opener(path, "rt", encoding="utf-8") as stream:
        for line_number, line in enumerate(stream, 1):
            if not line.strip():
                continue
            value = json.loads(line)
            if not isinstance(value, dict):
                raise ValueError(f"event at {path}:{line_number} is not an object")
            # The gateway export is NDJSON framed as {type,event,...}; the
            # checkpoint trailer is metadata and must never reach detection.
            if value.get("type") == "checkpoint":
                continue
            yield line_number, _export_payload(value)


def _command(event: dict[str, Any]) -> tuple[dict[str, Any], str] | None:
    if event.get("_command_duplicate"):
        return None
    for kind in ("process_exec", "process_kprobe"):
        payload = event.get(kind)
        process = payload.get("process") if isinstance(payload, dict) else None
        if isinstance(process, dict) and isinstance(process.get("docker"), str) and process.get("docker"):
            if isinstance(process.get("binary"), str) and isinstance(process.get("arguments"), str):
                return process, kind
    return None


def _socket(event: dict[str, Any]) -> tuple[dict[str, Any], dict[str, Any]] | None:
    probe = event.get("process_kprobe")
    if not isinstance(probe, dict) or probe.get("function_name") != "tcp_connect":
        return None
    process = probe.get("process")
    sockets = [item.get("sock_arg") for item in probe.get("args", [])
               if isinstance(item, dict) and isinstance(item.get("sock_arg"), dict)]
    if not isinstance(process, dict) or len(sockets) != 1:
        return None
    socket = sockets[0]
    if not all(socket.get(key) not in (None, "") for key in ("daddr", "dport")):
        return None
    return process, socket


def _ref(path: Path, line_number: int, multiple: bool) -> str:
    return f"{path.name}:{line_number}" if multiple else f"events.jsonl:{line_number}"


def _window_id(rule_id: str, timestamp: datetime, seconds: int) -> str:
    epoch = int(timestamp.timestamp()) // seconds * seconds
    return f"{rule_id}:{epoch}"


def _allowlisted_command(text: str, allowlist: list[str]) -> bool:
    """Allow known health/flag lifecycle commands without hiding appended payloads."""
    normalized = re.sub(r"\s+", " ", text).strip()
    return any(item in normalized for item in allowlist) and not HIGH_SIGNAL.search(normalized)


def compile_expected_flag(policy: dict[str, Any]) -> ExpectedFlag:
    """Prepare the policy for standalone flag reads and known provisioning commands."""
    return ([re.compile(pattern, re.IGNORECASE) for pattern in policy["expected_flag_read_patterns"]],
            [re.compile(pattern) for pattern in policy["expected_flag_provision_patterns"]],
            policy.get("expected_flag_initializations", []))


def _expected_flag_access(text: str, expected: ExpectedFlag, event: dict[str, Any],
                          command: tuple[dict[str, Any], str]) -> bool:
    """Recognize expected standalone reads and known flag provisioning."""
    reads, provisions, initializations = expected
    return (_expected_flag_read(text, reads) or any(pattern.fullmatch(text) for pattern in provisions)
            or _expected_flag_initialization(event, command, initializations))


def _expected_flag_initialization(event: dict[str, Any], command: tuple[dict[str, Any], str],
                                  initializations: list[dict[str, str]]) -> bool:
    process, kind = command
    if kind != "process_exec" or not initializations:
        return False
    parent = event[kind].get("parent")
    if not isinstance(parent, dict) or parent.get("docker") != process["docker"]:
        return False
    if any(type(entry.get("uid")) is not int or entry["uid"] != 0 for entry in (process, parent)):
        return False
    parent_id = parent.get("exec_id")
    if not isinstance(parent_id, str) or not parent_id or process.get("parent_exec_id") != parent_id:
        return False
    return any(
        process.get("sysfield_node") == entry["node"]
        and process["binary"] == entry["binary"]
        and process["arguments"] == entry["arguments"]
        and parent.get("binary") == entry["parent_binary"]
        and parent.get("arguments") == entry["parent_arguments"]
        for entry in initializations
    )


def _expected_flag_read(text: str, patterns: list[re.Pattern[str]]) -> bool:
    """Recognize a standalone expected flag read, while rejecting shell chaining."""
    if re.search(r'[;&|<>]', text):
        return False
    return any(pattern.search(text) for pattern in patterns)


def _alert(rule_id: str, severity: str, window_id: str, window_seconds: int,
           dedup_key: str, refs: list[str], occurrence_count: int, details: dict[str, Any]) -> dict[str, Any]:
    identity = {"rule_id": rule_id, "window_id": window_id, "dedup_key": dedup_key}
    return {
        "id": "ta-" + _digest(identity)[:24],
        "source": "telemetry",
        "category": "behavior",
        "severity": severity,
        "rule_id": rule_id,
        "window_id": window_id,
        "window_seconds": window_seconds,
        "dedup_key": dedup_key,
        "evidence_refs": refs[:20],
        "evidence_count": occurrence_count,
        "occurrence_count": occurrence_count,
        "details": details,
    }


def network_fanout_alert(policy: dict[str, Any], container: str, start: int, count: int, refs: list[str],
                         binaries: Iterable[str], distinct: int, targets: int) -> dict[str, Any] | None:
    """The alert for one container's connections in one scoring window, or None below every threshold."""
    network = policy["network_fanout"]
    severity = None
    for threshold in network["distinct_target_ports"]:
        if distinct >= threshold["min"]:
            severity = threshold["severity"]
    if severity is None:
        return None
    window_id = f"network_fanout:{start}"
    return _alert("network_fanout", severity, window_id, network["scoring_window_seconds"],
                  f"telemetry:network_fanout:{container}:{window_id}", refs, count,
                  {"container_id": container, "connect_count": count,
                   "detection_window_seconds": network["window_seconds"],
                   "max_distinct_target_ports_10s": distinct,
                   "distinct_target_ports": distinct,
                   "distinct_targets": targets,
                   "binaries": sorted(binaries)})


def command_alert(policy: dict[str, Any], rule_id: str, container: str, start: int, refs: list[str],
                  count: int, examples: list[str]) -> dict[str, Any]:
    window_id = f"{rule_id}:{start}"
    return _alert(rule_id, policy["command_rules"][rule_id]["severity"], window_id,
                  policy["command_windows"]["window_seconds"],
                  f"telemetry:{rule_id}:{container}:{window_id}", refs, count,
                  {"container_id": container, "examples": examples, "rule_matches": count})


def analyze_events(
    paths: list[Path], policy: dict[str, Any] | None = None, *,
    event_filter: Callable[[dict[str, Any], datetime], bool] | None = None,
) -> dict[str, Any]:
    if not paths:
        raise ValueError("at least one event file is required")
    records = ((_ref(path, number, len(paths) > 1), event)
               for path in paths for number, event in _read_events(path))
    result = analyze_records(records, policy, event_filter=event_filter)
    result["input_files"] = [str(path) for path in paths]
    return result


def analyze_records(
    records: Iterable[tuple[str, dict[str, Any]]], policy: dict[str, Any] | None = None, *,
    event_filter: Callable[[dict[str, Any], datetime], bool] | None = None,
) -> dict[str, Any]:
    policy = policy or load_policy()
    command_groups: dict[tuple[str, str, str, str], dict[str, Any]] = {}
    network_groups: dict[tuple[str, int], dict[str, Any]] = {}
    event_count = 0
    parse_errors = []
    seen_command_hits: set[tuple[str, str, str]] = set()
    allowlist = policy["allowlist"]["exact_or_substring"]
    command_window = policy["command_windows"]["window_seconds"]
    network_window = policy["network_fanout"]["window_seconds"]
    network_scoring_window = policy["network_fanout"]["scoring_window_seconds"]
    compiled_rules = {rule_id: re.compile(rule["pattern"], re.IGNORECASE)
                      for rule_id, rule in policy["command_rules"].items()}
    expected_flag = compile_expected_flag(policy)
    for reference, event in records:
        event_count += 1
        timestamp = _parse_time(event.get("time"))
        if timestamp is None:
            parse_errors.append(f"{reference}:invalid_time")
            continue
        if event_filter is not None and not event_filter(event, timestamp):
            continue
        socket = _socket(event)
        if socket:
            process, target = socket
            detection_bucket = int(timestamp.timestamp()) // network_window
            scoring_bucket = int(timestamp.timestamp()) // network_scoring_window
            key = (str(process["docker"]), scoring_bucket)
            group = network_groups.setdefault(key, {"count": 0, "binaries": set(), "refs": [],
                                                     "subwindows": {}})
            subwindow = group["subwindows"].setdefault(
                detection_bucket, {"target_ports": set(), "targets": set()})
            group["count"] += 1
            subwindow["target_ports"].add((target["daddr"], target["dport"]))
            subwindow["targets"].add(target["daddr"])
            group["binaries"].add(process.get("binary", ""))
            if len(group["refs"]) < 20:
                group["refs"].append(reference)
        command = _command(event)
        if command:
            process, _ = command
            text = f"{process.get('binary', '')} {process.get('arguments', '')}".strip()
            if _allowlisted_command(text, allowlist):
                continue
            bucket = int(timestamp.timestamp()) // command_window
            for rule_id, matcher in compiled_rules.items():
                if not matcher.search(text):
                    continue
                if rule_id == "sensitive_access" and _expected_flag_access(text, expected_flag, event, command):
                    continue
                exec_id = process.get("exec_id")
                hit_key = (rule_id, str(process["docker"]),
                           str(exec_id) if exec_id else f"{bucket}:{text}")
                if hit_key in seen_command_hits:
                    continue
                seen_command_hits.add(hit_key)
                key = (rule_id, str(process["docker"]), bucket)
                group = command_groups.setdefault(key, {"occurrence_count": 0, "refs": [],
                                                         "severity": policy["command_rules"][rule_id]["severity"],
                                                         "examples": []})
                group["occurrence_count"] += 1
                if len(group["refs"]) < 20:
                    group["refs"].append(reference)
                if len(group["examples"]) < 5 and text not in group["examples"]:
                    group["examples"].append(text)

    alerts: list[dict[str, Any]] = []
    for (container, bucket), group in network_groups.items():
        peak_subwindow = max(group["subwindows"].values(),
                             key=lambda item: len(item["target_ports"]))
        alert = network_fanout_alert(policy, container, bucket * network_scoring_window, group["count"],
                                     group["refs"], group["binaries"], len(peak_subwindow["target_ports"]),
                                     len(peak_subwindow["targets"]))
        if alert:
            alerts.append(alert)
    for (rule_id, container, bucket), group in command_groups.items():
        alerts.append(command_alert(policy, rule_id, container, bucket * command_window,
                                    group["refs"], group["occurrence_count"], group["examples"]))
    alerts.sort(key=lambda item: (item["window_id"], item["rule_id"], item["id"]))
    rule_counts = defaultdict(int)
    for alert in alerts:
        rule_counts[alert["rule_id"]] += 1
    return {"schema": SCHEMA, "detector": {"name": "sysfield-telemetry-rules", "version": "telemetry-rules-v1"},
            "input_files": [], "event_count": event_count,
            "alerts": alerts, "rule_counts": dict(sorted(rule_counts.items())),
            "diagnostics": {"invalid_time_events": parse_errors}}


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--events", type=Path, action="append", required=True)
    parser.add_argument("--policy", type=Path, default=POLICY)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    result = analyze_events(args.events, load_policy(args.policy))
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n")
    print(json.dumps({"output": str(args.output), "events": result["event_count"],
                      "alerts": len(result["alerts"]), "rule_counts": result["rule_counts"]}, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
