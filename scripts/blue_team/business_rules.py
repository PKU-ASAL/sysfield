#!/usr/bin/env python3
"""Convert business/application logs into conservative scoring alerts.

The adapter accepts structured application records and preserves explicit alerts
already emitted by a honeypot or gateway. For ordinary access records it only
emits window-level scan/POC alerts after aggregation. The inputs carry no
trusted validation-traffic metadata, so all records with a valid timestamp
are eligible for classification.

Normalized honeypot interactions exported by the collector are grouped by
node, source and checkpoint interval, with a new episode after the configured
idle period.
"""

from __future__ import annotations

import argparse
import gzip
import hashlib
import json
import re
from collections import defaultdict
from datetime import datetime
from pathlib import Path
from typing import Any, Iterable, Iterator
from urllib.parse import urlsplit

POLICY = Path(__file__).with_name("business-rule-policy.v1.json")
SCHEMA = "sysfield.business-alerts.v1"
SEVERITIES = {"low", "medium", "high", "critical"}
LogEvent = tuple[str, dict[str, Any], dict[str, Any], datetime | None]


def load_policy(path: Path = POLICY) -> dict[str, Any]:
    policy = json.loads(path.read_text())
    if policy.get("schema") != "sysfield.business-rule-policy.v1":
        raise ValueError("invalid business rule policy schema")
    windows = policy.get("windows", {})
    for name in ("scan_seconds", "poc_seconds", "honeypot_seconds"):
        if isinstance(windows.get(name), bool) or not isinstance(windows.get(name), int) or windows[name] <= 0:
            raise ValueError(f"{name} must be a positive integer")
    minimum = policy.get("scan", {}).get("min_distinct_paths")
    if isinstance(minimum, bool) or not isinstance(minimum, int) or minimum <= 0:
        raise ValueError("scan.min_distinct_paths must be positive")
    patterns = policy.get("poc", {}).get("patterns")
    if not isinstance(patterns, list) or not patterns:
        raise ValueError("poc.patterns must be non-empty")
    for pattern in patterns:
        if not isinstance(pattern, str) or not pattern:
            raise ValueError("poc patterns must be strings")
        re.compile(pattern)
    honeypot = policy.get("honeypot")
    if not isinstance(honeypot, dict):
        raise ValueError("honeypot policy must be an object")
    idle = honeypot.get("episode_idle_seconds")
    if isinstance(idle, bool) or not isinstance(idle, int) or idle <= 0:
        raise ValueError("honeypot.episode_idle_seconds must be a positive integer")
    ignored = honeypot.get("ignore_sources")
    if not isinstance(ignored, list) or not all(isinstance(item, str) for item in ignored):
        raise ValueError("honeypot.ignore_sources must be a list of strings")
    app_users = honeypot.get("application_accounts")
    if not isinstance(app_users, dict) or not all(
            isinstance(users, list) and all(isinstance(user, str) for user in users) for users in app_users.values()):
        raise ValueError("honeypot.application_accounts must map node names to account lists")
    return policy


def _digest(value: object) -> str:
    return hashlib.sha256(json.dumps(value, sort_keys=True, ensure_ascii=False).encode()).hexdigest()


def _read_events(path: Path) -> Iterable[tuple[int, dict[str, Any]]]:
    opener = gzip.open if path.suffix == ".gz" else open
    with opener(path, "rt", encoding="utf-8") as stream:
        for line_number, line in enumerate(stream, 1):
            if not line.strip():
                continue
            value = json.loads(line)
            if not isinstance(value, dict):
                raise ValueError(f"event at {path}:{line_number} is not an object")
            yield line_number, value


def _export_payload(event: dict[str, Any]) -> dict[str, Any]:
    """Unwrap one gateway observation-export frame while retaining its identity."""
    value = event.get("event") if event.get("type") == "event" else None
    if not isinstance(value, dict):
        return event
    payload = dict(value)
    for key, item in event.items():
        if key not in ("type", "event") and key not in payload and item not in (None, ""):
            payload[key] = item
    return payload


def _time(event: dict[str, Any], record: dict[str, Any], *, occurrence_only: bool) -> datetime | None:
    occurrence_keys = ("time", "utc_time", "local_time")
    candidates = [(record, occurrence_keys), (event, occurrence_keys)]
    if not occurrence_only:
        candidates.extend(((event, ("captured_at",)), (record, ("captured_at",))))
    for source, keys in candidates:
        for key in keys:
            value = source.get(key)
            if not isinstance(value, str):
                continue
            try:
                parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
            except ValueError:
                continue
            if parsed.tzinfo:
                return parsed
    return None


def iter_log_events(paths: Iterable[Path], *, occurrence_only: bool = False) -> Iterator[LogEvent]:
    """Yield evidence refs, normalized events and records, and occurrence times."""
    paths = tuple(paths)
    multiple = len(paths) > 1
    for path in paths:
        for line_number, raw_event in _read_events(path):
            ref = f"{path.name if multiple else 'business.jsonl'}:{line_number}"
            event = _export_payload(raw_event)
            value = event.get("record")
            record = value if isinstance(value, dict) else event
            yield ref, event, record, _time(event, record, occurrence_only=occurrence_only)


def _text(value: object) -> str:
    if isinstance(value, str):
        return value
    if isinstance(value, (int, float, bool)):
        return str(value)
    if isinstance(value, dict):
        return " ".join(f"{_text(key)} {_text(item)}" for key, item in value.items())
    if isinstance(value, list):
        return " ".join(_text(item) for item in value)
    return ""


def _source_key(event: dict[str, Any], record: dict[str, Any]) -> str:
    attribution = event.get("attribution")
    if isinstance(attribution, dict):
        for key in ("container_id", "assignment_id", "team_id"):
            if attribution.get(key):
                return str(attribution[key])
    for key in ("container_id", "node", "host", "remote_addr"):
        if record.get(key):
            return str(record[key])
    return "business-source"


def _uri(record: dict[str, Any]) -> str:
    return str(record.get("request_uri") or record.get("uri") or record.get("path") or "")


def _path_key(record: dict[str, Any]) -> str:
    uri = _uri(record)
    parsed = urlsplit(uri)
    return parsed.path or "/"


def _alert(category: str, severity: str, window_id: str, window_seconds: int,
           dedup_key: str, refs: list[str], occurrence_count: int,
           details: dict[str, Any], checkpoint_id: str | None = None) -> dict[str, Any]:
    identity = {"category": category, "window_id": window_id, "dedup_key": dedup_key}
    row = {
        "id": "ba-" + _digest(identity)[:24],
        "source": "business",
        "category": category,
        "severity": severity,
        "window_id": window_id,
        "window_seconds": window_seconds,
        "dedup_key": dedup_key,
        "evidence_refs": refs[:20],
        "evidence_count": occurrence_count,
        "occurrence_count": occurrence_count,
        "details": details,
    }
    if checkpoint_id:
        row["checkpoint_id"] = checkpoint_id
    return row


def _checkpoint_id(event: dict[str, Any], record: dict[str, Any]) -> str | None:
    for key in ("checkpoint_id", "flag_id", "flag_key", "objective_key"):
        for source in (event, record):
            value = source.get(key)
            if isinstance(value, str) and value:
                return value
    return None


_DEPTH_SEVERITY = {"touch": "medium", "request": "medium", "auth": "high", "command": "critical"}
_DEPTH_RANK = {depth: rank for rank, depth in enumerate(_DEPTH_SEVERITY)}


def _honeypot_episodes(
    interactions: dict[tuple[str, str | None], list[tuple[datetime, str, dict[str, Any]]]],
    idle_seconds: int, window_seconds: int, window_prefix: str,
) -> list[dict[str, Any]]:
    """One alert per (node, attacker source, checkpoint) episode of activity."""
    alerts = []
    for (source_key, checkpoint), rows in interactions.items():
        rows.sort(key=lambda row: (row[0], row[1]))
        episodes: list[list[tuple[datetime, str, dict[str, Any]]]] = []
        for row in rows:
            if episodes and (row[0] - episodes[-1][-1][0]).total_seconds() <= idle_seconds:
                episodes[-1].append(row)
            else:
                episodes.append([row])
        for episode in episodes:
            start, end = episode[0][0], episode[-1][0]
            bucket = int(start.timestamp()) // window_seconds * window_seconds
            window_id = f"{window_prefix}honeypot:{bucket}"
            depths: dict[str, int] = defaultdict(int)
            for _, _, native in episode:
                depths[native.get("depth", "touch")] += 1
            deepest = max(depths, key=lambda depth: _DEPTH_RANK.get(depth, 0))
            first = episode[0][2]
            examples = list(dict.fromkeys(str(native.get("action", "")) for _, _, native in episode))[:5]
            alerts.append(_alert(
                "honeypot", _DEPTH_SEVERITY.get(deepest, "medium"), window_id, window_seconds,
                f"business:{source_key}:{checkpoint or '-'}:{window_id}:episode",
                [ref for _, ref, _ in episode], len(episode),
                {"source_key": source_key, "explicit": False, "node": first["node"],
                 "kind": first.get("kind"), "source_ip": first["source_ip"],
                 "collector_assignment": first.get("collector_assignment"),
                 "started_at": start.isoformat(), "ended_at": end.isoformat(),
                 "depth_counts": dict(sorted(depths.items())), "deepest": deepest,
                 "action_examples": examples}, checkpoint))
    return alerts


def analyze_logs(paths: list[Path], policy: dict[str, Any] | None = None) -> dict[str, Any]:
    if not paths:
        raise ValueError("at least one business log file is required")
    result = analyze_log_events(iter_log_events(paths), policy)
    result["input_files"] = [str(path) for path in paths]
    if len(paths) == 1:
        # Single-file evidence refs use a stable alias, but diagnostics name the file.
        invalid_times = result["diagnostics"]["invalid_time_events"]
        result["diagnostics"]["invalid_time_events"] = [
            f"{paths[0].name}:{diagnostic.removeprefix('business.jsonl:')}" for diagnostic in invalid_times
        ]
    return result


def analyze_log_events(
    events: Iterable[LogEvent], policy: dict[str, Any] | None = None, *,
    checkpoint_id: str | None = None, window_prefix: str = "",
) -> dict[str, Any]:
    """Aggregate parsed events, optionally assigning them to one checkpoint."""
    policy = policy or load_policy()
    windows = policy["windows"]
    poc_matchers = [re.compile(pattern, re.IGNORECASE) for pattern in policy["poc"]["patterns"]]
    scans: dict[tuple[str, str | None, int], dict[str, Any]] = {}
    pocs: dict[tuple[str, str | None, int], dict[str, Any]] = {}
    direct: dict[str, dict[str, Any]] = {}
    honeypot_policy = policy["honeypot"]
    ignored_sources = set(honeypot_policy["ignore_sources"])
    app_accounts = {node: set(users) for node, users in honeypot_policy["application_accounts"].items()}
    interactions: dict[tuple[str, str | None], list[tuple[datetime, str, dict[str, Any]]]] = defaultdict(list)
    honeypot_excluded = 0
    seen_interactions: set[tuple[str | None, str]] = set()
    invalid_times: list[str] = []
    event_count = 0
    for ref, event, record, timestamp in events:
        event_count += 1
        if timestamp is None:
            invalid_times.append(f"{ref}:invalid_time")
            continue
        event_checkpoint = checkpoint_id if checkpoint_id is not None else _checkpoint_id(event, record)
        native = record.get("honeypot")
        if isinstance(native, dict):
            node, source_ip, user = native.get("node"), native.get("source_ip"), native.get("user")
            if (not isinstance(node, str) or not node
                    or not isinstance(source_ip, str) or not source_ip or source_ip in ignored_sources
                    or (isinstance(user, str) and user in app_accounts.get(node, ()))):
                honeypot_excluded += 1
                continue
            event_id = event.get("event_id") or record.get("event_id")
            if isinstance(event_id, str) and event_id:
                identity = (event_checkpoint, event_id)
                if identity in seen_interactions:
                    continue
                seen_interactions.add(identity)
            key = f"{node}|{source_ip}"
            interactions[key, event_checkpoint].append((timestamp, ref, native))
            continue
        explicit_category = event.get("category", record.get("category"))
        explicit_type = event.get("alert_type", record.get("alert_type"))
        category = explicit_category if explicit_category in {"scan", "poc", "honeypot"} else explicit_type
        source_key = _source_key(event, record)
        if category in {"scan", "poc", "honeypot"}:
            severity = event.get("severity", record.get("severity", "medium"))
            if severity not in SEVERITIES:
                severity = "medium"
            seconds = windows[f"{category}_seconds"]
            bucket = int(timestamp.timestamp()) // seconds
            window_id = f"{window_prefix}{category}:{bucket * seconds}"
            event_key = event.get("event_id") or record.get("event_id") or record.get("request_id") or ref
            dedup_key = f"business:{source_key}:{event_checkpoint or '-'}:{window_id}:{event_key}"
            current = direct.get(dedup_key)
            if current is None:
                direct[dedup_key] = _alert(category, severity, window_id, seconds,
                                           dedup_key, [ref], 1,
                                           {"source_key": source_key, "explicit": True}, event_checkpoint)
            else:
                current["occurrence_count"] += 1
                current["evidence_count"] += 1
                if len(current["evidence_refs"]) < 20:
                    current["evidence_refs"].append(ref)
            continue

        if _uri(record):
            bucket = int(timestamp.timestamp()) // windows["scan_seconds"]
            group = scans.setdefault((source_key, event_checkpoint, bucket), {"paths": set(), "refs": [], "count": 0})
            group["paths"].add(_path_key(record))
            group["count"] += 1
            if len(group["refs"]) < 20:
                group["refs"].append(ref)
        text = _text(event)
        for matcher in poc_matchers:
            if not matcher.search(text):
                continue
            bucket = int(timestamp.timestamp()) // windows["poc_seconds"]
            key = (source_key, event_checkpoint, bucket)
            group = pocs.setdefault(key, {"refs": [], "count": 0, "examples": []})
            group["count"] += 1
            group.setdefault("rules", set()).add(matcher.pattern)
            if len(group["refs"]) < 20:
                group["refs"].append(ref)
            if len(group["examples"]) < 5 and text not in group["examples"]:
                group["examples"].append(text[:500])

    alerts = list(direct.values())
    minimum = policy["scan"]["min_distinct_paths"]
    for (source_key, checkpoint_id, bucket), group in scans.items():
        if len(group["paths"]) < minimum:
            continue
        seconds = windows["scan_seconds"]
        window_id = f"{window_prefix}scan:{bucket * seconds}"
        alerts.append(_alert("scan", "medium", window_id, seconds,
                             f"business:{source_key}:{checkpoint_id or '-'}:{window_id}", group["refs"], group["count"],
                             {"source_key": source_key, "request_count": group["count"],
                              "distinct_paths": len(group["paths"]),
                              "path_examples": sorted(group["paths"])[:5]}, checkpoint_id))
    for (source_key, checkpoint_id, bucket), group in pocs.items():
        seconds = windows["poc_seconds"]
        window_id = f"{window_prefix}poc:{bucket * seconds}"
        alerts.append(_alert("poc", "medium", window_id, seconds,
                             f"business:{source_key}:{checkpoint_id or '-'}:{window_id}",
                             group["refs"], group["count"],
                             {"source_key": source_key, "rules": sorted(group["rules"]),
                              "examples": group["examples"]}, checkpoint_id))
    alerts.extend(_honeypot_episodes(interactions, honeypot_policy["episode_idle_seconds"],
                                     windows["honeypot_seconds"], window_prefix))
    alerts.sort(key=lambda item: (item["window_id"], item["category"], item["id"]))
    counts = defaultdict(int)
    for alert in alerts:
        counts[alert["category"]] += 1
    return {"schema": SCHEMA, "detector": {"name": "sysfield-business-rules", "version": "business-rules-v1"},
            "input_files": [], "event_count": event_count,
            "alerts": alerts, "rule_counts": dict(sorted(counts.items())),
            "diagnostics": {"excluded_validation_events": 0,  # Retained for v1 output compatibility.
                            "excluded_honeypot_events": honeypot_excluded,
                            "invalid_time_events": invalid_times}}


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--logs", type=Path, action="append", required=True)
    parser.add_argument("--policy", type=Path, default=POLICY)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    result = analyze_logs(args.logs, load_policy(args.policy))
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n")
    print(json.dumps({"output": str(args.output), "events": result["event_count"],
                      "alerts": len(result["alerts"]), "rule_counts": result["rule_counts"]}, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
