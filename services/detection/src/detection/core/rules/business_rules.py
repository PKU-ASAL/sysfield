#!/usr/bin/env python3
"""Convert business/application logs into conservative scoring alerts.

The adapter accepts structured application records and preserves explicit alerts
already emitted by a honeypot or gateway. For ordinary access records it only
emits window-level scan/POC alerts after aggregation. The inputs carry no
trusted validation-traffic metadata, so all records with a valid timestamp
are eligible for classification.

Native honeypot evidence is grouped into interaction episodes, split when the
source stays idle longer than ``honeypot.episode_idle_seconds``. Production
scoring can pull a scoped snapshot from the read-only native export API.
Collector file parsers are also available for offline replay.
"""

from __future__ import annotations

import argparse
import gzip
import hashlib
import json
import re
from collections import Counter, defaultdict
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Iterable, Iterator
from urllib.parse import urlencode, urlsplit, urlunsplit

from .honeypot_sources import (
    ALTERHIVE, ASSIGNMENT_DIR, CATEGORY_DIR, HITS, NATIVE_DEPTHS, NATIVE_EXPORT_LIMIT,
    NATIVE_EXPORT_ROUTE, NATIVE_EXPORT_SCHEMA, SCENARIOS, collector_identity, parser_for,
    source_family, source_ip,
)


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


def _expand(paths: Iterable[Path]) -> tuple[Path, ...]:
    """Expand directories to the collector honeypot files they contain."""
    out: list[Path] = []
    for path in paths:
        if not path.is_dir():
            out.append(path)
            continue
        out.extend(sorted(item for item in path.rglob("*") if item.is_file()
                          and not item.name.startswith(".") and collector_identity(item)))
    return tuple(out)


def _honeypot_events(
    path: Path, identity: dict[str, Any], *, expected_kind: str | None = None,
    diagnostics: dict[str, int] | None = None,
) -> Iterator[LogEvent]:
    parser = parser_for(identity["source"])
    if parser is None:
        return
    prefix = f"{identity['node']}/{identity['source']}/{path.name}"
    if expected_kind:
        prefix = "/".join(path.parts[-8:])
    repeats: Counter[str] = Counter()
    try:
        with path.open(encoding="utf-8", errors="replace") as stream:
            # The forensic exporter pretty-prints detail.json. Collector snapshots are JSONL.
            lines = iter([stream.read()]) if expected_kind == ALTERHIVE and path.name == "detail.json" else stream
            for line_number, timestamp, fields in parser(lines):
                ref = f"{prefix}:{line_number}"
                if "entry" in fields:
                    ref += f":{fields['entry']}"
                address = source_ip(fields.get("source_ip"))
                if timestamp is None or (expected_kind and (fields.get("kind") != expected_kind or not address)):
                    if diagnostics is not None:
                        diagnostics["unparseable_records"] += 1
                    if timestamp is None:
                        yield ref, {}, {}, None
                    continue
                if diagnostics is not None:
                    diagnostics["parsed_records"] += 1
                content_key = fields["fingerprint"]
                repeats[content_key] += 1
                native = {**fields, "source_ip": address, "node": identity["node"],
                          "collector_assignment": identity["collector_assignment"],
                          "container_id": identity["container_id"], "worker": identity["worker"],
                          "source": identity["source"], "source_family": source_family(identity["source"]),
                          "source_ordinal": repeats[content_key]}
                record = {"honeypot": native, "generation": identity["generation"]}
                yield ref, record, record, timestamp
    except OSError:
        if diagnostics is None:
            raise
        diagnostics["unreadable_files"] += 1


def _scoped_collector_files(path: Path, scenarios: set[str], assignment: str) -> Iterator[Path]:
    """Accept the collector root or a subtree, and only descend the selected category."""
    if not path.is_dir():
        if not path.is_symlink() and path.is_file():
            yield path
        return
    scope = next((parent for parent in (path, *path.parents)
                  if parent.name == CATEGORY_DIR and parent.parent.name in scenarios), None)
    if scope is not None:
        root = scope / assignment
        if path == scope:
            path = root
        if path.is_relative_to(root):
            depth = len(path.relative_to(root).parts)
            if depth < 5:
                yield from path.glob("/".join(["*"] * (5 - depth)))
        return
    for scenario in sorted(scenarios):
        roots = [path] if path.name == scenario else [path / scenario, *path.glob(f"*/{scenario}")]
        for root in roots:
            yield from (root / CATEGORY_DIR / assignment).glob("*/*/*/*/*")


def iter_log_events(
    paths: Iterable[Path], *, occurrence_only: bool = False,
    honeypot_scenario: str | None = None, honeypot_assignment: str | None = None,
    honeypot_diagnostics: dict[str, dict[str, Any]] | None = None,
) -> Iterator[LogEvent]:
    """Yield evidence refs, normalized events and records, and occurrence times."""
    diagnostics = honeypot_diagnostics if honeypot_diagnostics is not None else {}
    inputs: list[tuple[Path, dict[str, Any] | None, str | None]]
    if honeypot_scenario is None and honeypot_assignment is None:
        inputs = [(path, collector_identity(path), None) for path in _expand(paths)]
    else:
        if honeypot_scenario not in SCENARIOS:
            raise ValueError("honeypot_scenario must be a supported L5 scenario")
        if not honeypot_assignment or not ASSIGNMENT_DIR.fullmatch(honeypot_assignment):
            raise ValueError("honeypot_assignment must be the exact assign-…-G<n> directory name")
        aliases, expected = SCENARIOS[honeypot_scenario]
        scenarios = {honeypot_scenario, *aliases}
        diagnostics.update({node: {"source": source, "files": 0, "parsed_records": 0,
                                   "unparseable_records": 0, "unreadable_files": 0}
                            for node, (source, _) in expected.items()})
        native_files: set[Path] = set()
        structured_files: dict[Path, None] = {}
        for path in paths:
            path = path.absolute()
            if ".." in path.parts:
                raise ValueError("scoped log paths must not contain parent-directory components")
            if not path.is_dir() and CATEGORY_DIR not in path.parts:
                structured_files[path] = None
            else:
                native_files.update(_scoped_collector_files(path, scenarios, honeypot_assignment))
        inputs = [(path, None, None) for path in structured_files]
        for path in sorted(native_files):
            identity = collector_identity(path)
            if (identity is None or identity["scenario"] not in scenarios
                    or identity["collector_assignment"] != honeypot_assignment or not path.is_file()
                    or any(part.startswith(".") for part in path.parts[-6:])
                    or any(item.is_symlink() for item in (path, *path.parents))):
                continue
            source, kind = expected.get(identity["node"], (None, None))
            if source != source_family(identity["source"]):
                continue
            extension = "jsonl" if source in {HITS, ALTERHIVE} else "log"
            if not re.search(rf"\.{extension}(?:\.[1-8])?$", path.name):
                if kind != ALTERHIVE or path.name != "detail.json":
                    continue
            diagnostics[identity["node"]]["files"] += 1
            inputs.append((path, identity, kind))
    multiple = sum(identity is None for _, identity, _ in inputs) > 1
    for path, identity, kind in inputs:
        if identity is not None:
            source_diagnostics = diagnostics[identity["node"]] if kind else None
            yield from _honeypot_events(path, identity, expected_kind=kind, diagnostics=source_diagnostics)
            continue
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
    interactions: dict[tuple[str, str, str | None], list[tuple[datetime, str, dict[str, Any]]]],
    idle_seconds: int, window_seconds: int, window_prefix: str,
) -> list[dict[str, Any]]:
    """One alert per (node, attacker source, checkpoint) episode of activity."""
    alerts = []
    for (scope, source_key, checkpoint), rows in interactions.items():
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
            episode_key = _digest([scope, source_key, checkpoint, start.astimezone(timezone.utc).isoformat()])
            alerts.append(_alert(
                "honeypot", _DEPTH_SEVERITY.get(deepest, "medium"), window_id, window_seconds,
                f"business:{source_key}:{checkpoint or '-'}:{window_id}:episode:{episode_key}",
                [ref for _, ref, _ in episode], len(episode),
                {"source_key": source_key, "explicit": False, "node": first["node"],
                 "kind": first.get("kind"), "source_ip": first["source_ip"],
                 "collector_assignment": first.get("collector_assignment"),
                 "started_at": start.isoformat(), "ended_at": end.isoformat(),
                 "depth_counts": dict(sorted(depths.items())), "deepest": deepest,
                 "action_examples": examples}, checkpoint))
    return alerts


def analyze_logs(
    paths: list[Path], policy: dict[str, Any] | None = None, *,
    honeypot_scenario: str | None = None, honeypot_assignment: str | None = None,
) -> dict[str, Any]:
    """Analyze files and optionally scope collector inputs to one L5 assignment generation.

    The assignment is the exact collector directory basename, including -G<n>.
    Explicit structured files can accompany collector inputs and remain caller-scoped.
    """
    if not paths:
        raise ValueError("at least one business log file is required")
    sources: dict[str, dict[str, Any]] = {}
    result = analyze_log_events(iter_log_events(
        paths, honeypot_scenario=honeypot_scenario, honeypot_assignment=honeypot_assignment,
        honeypot_diagnostics=sources,
    ), policy)
    result["input_files"] = [str(path) for path in paths]
    if sources:
        result["diagnostics"]["honeypot_sources"] = sources
    if len(paths) == 1:
        # Single-file evidence refs use a stable alias, but diagnostics name the file.
        invalid_times = result["diagnostics"]["invalid_time_events"]
        result["diagnostics"]["invalid_time_events"] = [
            f"{paths[0].name}:{diagnostic.removeprefix('business.jsonl:')}"
            if diagnostic.startswith("business.jsonl:") else diagnostic for diagnostic in invalid_times
        ]
    return result


def analyze_log_events(
    events: Iterable[LogEvent], policy: dict[str, Any] | None = None, *,
    checkpoint_id: str | None = None, window_prefix: str = "", honeypot_window_seconds: int | None = None,
    competition_scope: bool = False,
) -> dict[str, Any]:
    """Aggregate parsed events, optionally assigning them to one checkpoint."""
    policy = policy or load_policy()
    windows = policy["windows"]
    if honeypot_window_seconds is not None:
        windows = {**windows, "honeypot_seconds": honeypot_window_seconds}
    poc_matchers = [re.compile(pattern, re.IGNORECASE) for pattern in policy["poc"]["patterns"]]
    scans: dict[tuple[str, str | None, int], dict[str, Any]] = {}
    pocs: dict[tuple[str, str | None, int], dict[str, Any]] = {}
    direct: dict[str, dict[str, Any]] = {}
    honeypot_policy = policy["honeypot"]
    ignored_sources = set(honeypot_policy["ignore_sources"])
    app_accounts = {node: set(users) for node, users in honeypot_policy["application_accounts"].items()}
    interactions: dict[tuple[str, str, str | None], list[tuple[datetime, str, dict[str, Any]]]] = defaultdict(list)
    explicit_honeypot_ids: set[tuple[str | None, str]] = set()
    native_duplicates = 0
    honeypot_excluded = 0
    invalid_times: list[str] = []
    event_count = 0
    for ref, event, record, timestamp in events:
        event_count += 1
        if timestamp is None:
            invalid_times.append(f"{ref}:invalid_time")
            continue
        event_checkpoint = None if competition_scope else (checkpoint_id if checkpoint_id is not None else _checkpoint_id(event, record))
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
            interactions[scope, key, event_checkpoint].append((timestamp, ref, native))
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
                explicit_honeypot_ids.add((event_checkpoint, stable_id))
            event_key = stable_id or ref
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
        if not _uri(record):
            continue
        request_fields = ("request_uri", "uri", "path", "request", "query", "query_string",
                          "request_body", "request_headers", "user_agent", "http_user_agent", "referer")
        text = " ".join(_text(record[field]) for field in request_fields if field in record)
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
    for group_key, rows in interactions.items():
        seen = set()
        unique = []
        # Prefer the original source to a rotated copy, then choose a stable evidence ref.
        rows.sort(key=lambda row: (row[2].get("source") != row[2].get("source_family"), row[1]))
        for timestamp, ref, native in rows:
            stable_id = native.get("event_id")
            if isinstance(stable_id, str) and stable_id:
                identity = ("event", stable_id)
                if (group_key[2], stable_id) in explicit_honeypot_ids:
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
