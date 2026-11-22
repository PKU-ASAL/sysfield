#!/usr/bin/env python3
"""Offline replay of business logs: native collector files and structured JSONL.

This is the adapter side of the business pipeline. It reads files from disk, parses
each honeypot's native format (``honeypot_sources``) into normalized events and hands
them to the pure aggregation in ``core.rules.business_rules``. The running service does
not use it: it reads already normalized events through ``adapter.business_logs``.
"""

from __future__ import annotations

import argparse
import gzip
import json
import re
from collections import Counter
from pathlib import Path
from typing import Any, Iterable, Iterator

from ...core.rules.business_rules import POLICY, LogEvent, analyze_log_events, event_time, load_policy
from ...core.events import source_ip
from .honeypot_sources import (
    ALTERHIVE, ASSIGNMENT_DIR, CATEGORY_DIR, HITS, SCENARIOS, collector_identity, parser_for,
    source_family,
)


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
            yield ref, event, record, event_time(event, record, occurrence_only=occurrence_only)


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
