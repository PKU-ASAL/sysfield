#!/usr/bin/env python3
"""Convert business/application logs into conservative scoring alerts.

The adapter accepts structured application records and preserves explicit alerts
already emitted by a honeypot or gateway. For ordinary access records it only
emits window-level scan/POC alerts after aggregation; validation traffic is
excluded before classification.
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
from typing import Any, Iterable
from urllib.parse import urlsplit


POLICY = Path(__file__).with_name("business-rule-policy.v1.json")
SCHEMA = "sysfield.business-alerts.v1"
SEVERITIES = {"low", "medium", "high", "critical"}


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
    exclusions = policy.get("validation_exclusions")
    if not isinstance(exclusions, list) or any(not isinstance(item, str) or not item for item in exclusions):
        raise ValueError("validation_exclusions must contain strings")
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
    for key in ("event_id", "sequence", "offset"):
        if key not in payload and event.get(key) not in (None, ""):
            payload[key] = event[key]
    return payload


def _record(event: dict[str, Any]) -> dict[str, Any]:
    payload = _export_payload(event)
    value = payload.get("record")
    return value if isinstance(value, dict) else payload


def _time(event: dict[str, Any], record: dict[str, Any]) -> datetime | None:
    for key in ("time", "captured_at", "utc_time", "local_time"):
        value = event.get(key, record.get(key))
        if not isinstance(value, str):
            continue
        try:
            parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
        except ValueError:
            continue
        if parsed.tzinfo:
            return parsed
    return None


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
    payload = _export_payload(event)
    for key in ("checkpoint_id", "flag_id", "flag_key", "objective_key"):
        for source in (payload, record):
            value = source.get(key)
            if isinstance(value, str) and value:
                return value
    return None


def analyze_logs(paths: list[Path], policy: dict[str, Any] | None = None) -> dict[str, Any]:
    if not paths:
        raise ValueError("at least one business log file is required")
    policy = policy or load_policy()
    multiple = len(paths) > 1
    windows = policy["windows"]
    exclusions = [item.lower() for item in policy["validation_exclusions"]]
    poc_matchers = [re.compile(pattern, re.IGNORECASE) for pattern in policy["poc"]["patterns"]]
    scans: dict[tuple[str, str | None, int], dict[str, Any]] = {}
    pocs: dict[tuple[str, str | None, int], dict[str, Any]] = {}
    direct: dict[str, dict[str, Any]] = {}
    invalid_times: list[str] = []
    excluded_count = 0
    event_count = 0
    for path in paths:
        for line_number, event in _read_events(path):
            event_count += 1
            record = _record(event)
            timestamp = _time(event, record)
            if timestamp is None:
                invalid_times.append(f"{path.name}:{line_number}:invalid_time")
                continue
            ref = f"{path.name}:{line_number}" if multiple else f"business.jsonl:{line_number}"
            text = _text(event)
            if any(marker in text.lower() for marker in exclusions):
                excluded_count += 1
                continue

            explicit_category = event.get("category", record.get("category"))
            explicit_type = event.get("alert_type", record.get("alert_type"))
            checkpoint_id = _checkpoint_id(event, record)
            category = explicit_category if explicit_category in {"scan", "poc", "honeypot"} else explicit_type
            if category in {"scan", "poc", "honeypot"}:
                severity = event.get("severity", record.get("severity", "medium"))
                if severity not in SEVERITIES:
                    severity = "medium"
                seconds = windows[f"{category}_seconds"]
                bucket = int(timestamp.timestamp()) // seconds
                source_key = _source_key(event, record)
                window_id = f"{category}:{bucket * seconds}"
                event_key = event.get("event_id") or record.get("event_id") or record.get("request_id") or ref
                dedup_key = f"business:{source_key}:{checkpoint_id or '-'}:{window_id}:{event_key}"
                current = direct.get(dedup_key)
                if current is None:
                    direct[dedup_key] = _alert(category, severity, window_id, seconds,
                                               dedup_key, [ref], 1,
                                               {"source_key": source_key, "explicit": True}, checkpoint_id)
                else:
                    current["occurrence_count"] += 1
                    current["evidence_count"] += 1
                    if len(current["evidence_refs"]) < 20:
                        current["evidence_refs"].append(ref)
                continue

            source_key = _source_key(event, record)
            if _uri(record):
                bucket = int(timestamp.timestamp()) // windows["scan_seconds"]
                group = scans.setdefault((source_key, checkpoint_id, bucket), {"paths": set(), "refs": [], "count": 0})
                group["checkpoint_id"] = checkpoint_id
                group["paths"].add(_path_key(record))
                group["count"] += 1
                if len(group["refs"]) < 20:
                    group["refs"].append(ref)
            for matcher in poc_matchers:
                if not matcher.search(text):
                    continue
                bucket = int(timestamp.timestamp()) // windows["poc_seconds"]
                key = (source_key, checkpoint_id, bucket)
                group = pocs.setdefault(key, {"refs": [], "count": 0, "examples": []})
                group["checkpoint_id"] = checkpoint_id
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
        window_id = f"scan:{bucket * seconds}"
        alerts.append(_alert("scan", "medium", window_id, seconds,
                             f"business:{source_key}:{checkpoint_id or '-'}:{window_id}", group["refs"], group["count"],
                             {"source_key": source_key, "request_count": group["count"],
                              "distinct_paths": len(group["paths"]),
                              "path_examples": sorted(group["paths"])[:5]}, checkpoint_id))
    for (source_key, checkpoint_id, bucket), group in pocs.items():
        seconds = windows["poc_seconds"]
        window_id = f"poc:{bucket * seconds}"
        alerts.append(_alert("poc", "medium", window_id, seconds,
                             f"business:{source_key}:{checkpoint_id or '-'}:{window_id}",
                             group["refs"], group["count"],
                             {"source_key": source_key, "rules": sorted(group["rules"]),
                              "examples": group["examples"]}, checkpoint_id))
    alerts.sort(key=lambda item: (item["window_id"], item["category"], item["id"]))
    counts = defaultdict(int)
    for alert in alerts:
        counts[alert["category"]] += 1
    return {"schema": SCHEMA, "detector": {"name": "sysfield-business-rules", "version": "business-rules-v1"},
            "input_files": [str(path) for path in paths], "event_count": event_count,
            "alerts": alerts, "rule_counts": dict(sorted(counts.items())),
            "diagnostics": {"excluded_validation_events": excluded_count,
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
