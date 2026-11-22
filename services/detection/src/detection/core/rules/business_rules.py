#!/usr/bin/env python3
"""Aggregate normalized business/application events into scan, POC and honeypot alerts.

Pure logic: it takes events that are already parsed (evidence ref, event, record, time) and
never touches the filesystem except to load its policy. It preserves explicit alerts already
emitted by a honeypot or gateway; for ordinary access records it only emits window-level
scan/POC alerts after aggregation. The inputs carry no trusted validation-traffic metadata,
so all records with a valid timestamp are eligible for classification.

Native honeypot evidence is grouped into interaction episodes, split when the source stays
idle longer than ``honeypot.episode_idle_seconds``. Parsing native collector files lives in
``detection.adapter.collector``.
"""

from __future__ import annotations

import hashlib
import json
import re
from collections import defaultdict
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Iterable
from urllib.parse import urlsplit

from ..events import source_ip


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


def event_time(event: dict[str, Any], record: dict[str, Any], *, occurrence_only: bool) -> datetime | None:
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
    uri = record.get("request_uri") or record.get("uri")
    if not uri and any(record.get(field) for field in ("method", "request_method", "remote_addr", "user_agent")):
        uri = record.get("path")
    return uri if isinstance(uri, str) else ""


def _path_key(record: dict[str, Any]) -> str:
    uri = _uri(record)
    parsed = urlsplit(uri)
    return parsed.path or "/"


def _alert(category: str, severity: str, window_id: str, window_seconds: int,
           dedup_key: str, refs: list[str], occurrence_count: int,
           details: dict[str, Any]) -> dict[str, Any]:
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
    return row


_DEPTH_SEVERITY = {"touch": "medium", "request": "medium", "auth": "high", "command": "critical"}
_DEPTH_RANK = {depth: rank for rank, depth in enumerate(_DEPTH_SEVERITY)}


def _honeypot_episodes(
    interactions: dict[tuple[str, str], list[tuple[datetime, str, dict[str, Any]]]],
    idle_seconds: int, window_seconds: int, window_prefix: str,
) -> list[dict[str, Any]]:
    """One alert per (node, attacker source) episode of activity."""
    alerts = []
    for (scope, source_key), rows in interactions.items():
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
            examples = list(dict.fromkeys(
                native["action"] for _, _, native in episode if native.get("source_family") and "action" in native
            ))[:5]
            episode_key = _digest([scope, source_key, start.astimezone(timezone.utc).isoformat()])
            alerts.append(_alert(
                "honeypot", _DEPTH_SEVERITY.get(deepest, "medium"), window_id, window_seconds,
                f"business:{source_key}:{window_id}:episode:{episode_key}",
                [ref for _, ref, _ in episode], len(episode),
                {"source_key": source_key, "explicit": False, "node": first["node"],
                 "kind": first.get("kind"), "source_ip": first["source_ip"],
                 "collector_assignment": first.get("collector_assignment"),
                 "started_at": start.isoformat(), "ended_at": end.isoformat(),
                 "depth_counts": dict(sorted(depths.items())), "deepest": deepest,
                 "action_examples": examples}))
    return alerts


def analyze_log_events(
    events: Iterable[LogEvent], policy: dict[str, Any] | None = None, *,
    window_prefix: str = "", honeypot_window_seconds: int | None = None,
) -> dict[str, Any]:
    """Aggregate parsed events per environment; a flag label on an event never splits or labels an alert."""
    policy = policy or load_policy()
    windows = policy["windows"]
    if honeypot_window_seconds is not None:
        windows = {**windows, "honeypot_seconds": honeypot_window_seconds}
    poc_matchers = [re.compile(pattern, re.IGNORECASE) for pattern in policy["poc"]["patterns"]]
    scans: dict[tuple[str, int], dict[str, Any]] = {}
    pocs: dict[tuple[str, int], dict[str, Any]] = {}
    direct: dict[str, dict[str, Any]] = {}
    honeypot_policy = policy["honeypot"]
    ignored_sources = set(honeypot_policy["ignore_sources"])
    app_accounts = {node: set(users) for node, users in honeypot_policy["application_accounts"].items()}
    interactions: dict[tuple[str, str], list[tuple[datetime, str, dict[str, Any]]]] = defaultdict(list)
    explicit_honeypot_ids: set[str] = set()
    native_duplicates = 0
    honeypot_excluded = 0
    invalid_times: list[str] = []
    event_count = 0
    for ref, event, record, timestamp in events:
        event_count += 1
        if timestamp is None:
            invalid_times.append(f"{ref}:invalid_time")
            continue
        explicit_category = event.get("category", record.get("category"))
        explicit_type = event.get("alert_type", record.get("alert_type"))
        category = explicit_category if explicit_category in ("scan", "poc", "honeypot") else explicit_type
        native = record.get("honeypot")
        if isinstance(native, dict) and category not in ("scan", "poc", "honeypot"):
            node = native.get("node")
            address = source_ip(native.get("source_ip"))
            user = native.get("user")
            if (not isinstance(node, str) or not node or not address or address in ignored_sources
                    or (isinstance(user, str) and user in app_accounts.get(node, ()))):
                honeypot_excluded += 1
                continue
            scope = native.get("collector_assignment") or _digest([
                event.get("assignment_id"), event.get("generation"), _source_key(event, record),
            ])
            key = f"{node}|{address}"
            event_id = event.get("event_id") or record.get("event_id") or native.get("event_id")
            native = {**native, "source_ip": address, "event_id": event_id}
            interactions[scope, key].append((timestamp, ref, native))
            continue
        source_key = _source_key(event, record)
        if category in ("scan", "poc", "honeypot"):
            severity = event.get("severity", record.get("severity", "medium"))
            if severity not in SEVERITIES:
                severity = "medium"
            seconds = windows[f"{category}_seconds"]
            bucket = int(timestamp.timestamp()) // seconds
            window_id = f"{window_prefix}{category}:{bucket * seconds}"
            stable_id = event.get("event_id") or record.get("event_id") or record.get("request_id")
            if category == "honeypot" and isinstance(stable_id, str):
                explicit_honeypot_ids.add(stable_id)
            event_key = stable_id or ref
            dedup_key = f"business:{source_key}:{window_id}:{event_key}"
            current = direct.get(dedup_key)
            if current is None:
                direct[dedup_key] = _alert(category, severity, window_id, seconds,
                                           dedup_key, [ref], 1,
                                           {"source_key": source_key, "explicit": True})
            else:
                current["occurrence_count"] += 1
                current["evidence_count"] += 1
                if len(current["evidence_refs"]) < 20:
                    current["evidence_refs"].append(ref)
            continue

        if _uri(record):
            bucket = int(timestamp.timestamp()) // windows["scan_seconds"]
            group = scans.setdefault((source_key, bucket), {"paths": set(), "refs": [], "count": 0})
            group["paths"].add(_path_key(record))
            group["count"] += 1
            if len(group["refs"]) < 20:
                group["refs"].append(ref)
        if not _uri(record):
            continue
        request_fields = ("request_uri", "uri", "path", "request", "query", "query_string",
                          "request_body", "request_headers", "user_agent", "http_user_agent", "referer")
        text = " ".join(_text(record[field]) for field in request_fields if field in record)
        for matcher in poc_matchers:
            if not matcher.search(text):
                continue
            bucket = int(timestamp.timestamp()) // windows["poc_seconds"]
            key = (source_key, bucket)
            group = pocs.setdefault(key, {"refs": [], "count": 0, "examples": []})
            group["count"] += 1
            group.setdefault("rules", set()).add(matcher.pattern)
            if len(group["refs"]) < 20:
                group["refs"].append(ref)
            if len(group["examples"]) < 5 and text not in group["examples"]:
                group["examples"].append(text[:500])

    alerts = list(direct.values())
    minimum = policy["scan"]["min_distinct_paths"]
    for (source_key, bucket), group in scans.items():
        if len(group["paths"]) < minimum:
            continue
        seconds = windows["scan_seconds"]
        window_id = f"{window_prefix}scan:{bucket * seconds}"
        alerts.append(_alert("scan", "medium", window_id, seconds,
                             f"business:{source_key}:{window_id}", group["refs"], group["count"],
                             {"source_key": source_key, "request_count": group["count"],
                              "distinct_paths": len(group["paths"]),
                              "path_examples": sorted(group["paths"])[:5]}))
    for (source_key, bucket), group in pocs.items():
        seconds = windows["poc_seconds"]
        window_id = f"{window_prefix}poc:{bucket * seconds}"
        alerts.append(_alert("poc", "medium", window_id, seconds,
                             f"business:{source_key}:{window_id}",
                             group["refs"], group["count"],
                             {"source_key": source_key, "rules": sorted(group["rules"]),
                              "examples": group["examples"]}))
    for group_key, rows in interactions.items():
        seen = set()
        unique = []
        # Prefer the original source to a rotated copy, then choose a stable evidence ref.
        rows.sort(key=lambda row: (row[2].get("source") != row[2].get("source_family"), row[1]))
        for timestamp, ref, native in rows:
            stable_id = native.get("event_id")
            if isinstance(stable_id, str) and stable_id:
                identity = ("event", stable_id)
                if stable_id in explicit_honeypot_ids:
                    native_duplicates += 1
                    continue
            elif native.get("fingerprint") and native.get("source_family"):
                # A per-file occurrence ordinal preserves identical rows within a source
                # while collapsing overlapping copies of an inode or rotated archive.
                identity = ("collector", native["container_id"], native["source_family"],
                            native["fingerprint"], native["source_ordinal"])
            else:
                identity = ("reference", ref)
            if identity in seen:
                native_duplicates += 1
                continue
            seen.add(identity)
            unique.append((timestamp, ref, native))
        interactions[group_key] = unique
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
                            "duplicate_honeypot_events": native_duplicates,
                            "invalid_time_events": invalid_times}}
