#!/usr/bin/env python3
"""Periodically pull observation exports, run blue-team rules and settle windows.

The detector modules remain pure readers.  This command is the scheduler: it
optionally pulls gateway observation exports into a normalized local cache,
re-runs the rules over the cache, and submits closed windows to the versioned
penalty ledger.  Replaying a source is safe because alert IDs and window IDs
are idempotent.
"""

from __future__ import annotations

import argparse
import json
import os
import time
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from .business_rules import analyze_logs
from .export_client import ExportCache, HttpExportTransport
from .penalty_contract import PenaltyStore
from .telemetry_rules import analyze_events


def _split_checkpoint_alerts(
    alerts: list[dict[str, Any]], default_checkpoint: str | None = None
) -> tuple[dict[tuple[str, str], list[dict[str, Any]]], list[dict[str, Any]]]:
    grouped: dict[tuple[str, str], list[dict[str, Any]]] = {}
    unattributed: list[dict[str, Any]] = []
    for alert in alerts:
        checkpoint = alert.get("checkpoint_id") or default_checkpoint
        if not isinstance(checkpoint, str) or not checkpoint:
            unattributed.append(dict(alert))
            continue
        row = dict(alert)
        row["checkpoint_id"] = checkpoint
        grouped.setdefault((checkpoint, str(alert["window_id"])), []).append(row)
    return grouped, unattributed


def _write_unattributed(path: Path | None, alerts: list[dict[str, Any]]) -> None:
    if not path or not alerts:
        return
    path.parent.mkdir(parents=True, exist_ok=True)
    seen: set[str] = set()
    if path.exists():
        with path.open("r", encoding="utf-8") as stream:
            for line in stream:
                try:
                    value = json.loads(line)
                except json.JSONDecodeError:
                    continue
                if isinstance(value, dict) and isinstance(value.get("id"), str):
                    seen.add(value["id"])
    with path.open("a", encoding="utf-8") as stream:
        for alert in alerts:
            if alert.get("id") in seen:
                continue
            stream.write(json.dumps(alert, ensure_ascii=False, separators=(",", ":")) + "\n")
            if isinstance(alert.get("id"), str):
                seen.add(alert["id"])


def _by_window(alerts: list[dict[str, Any]]) -> dict[str, list[dict[str, Any]]]:
    grouped: dict[str, list[dict[str, Any]]] = {}
    for alert in alerts:
        grouped.setdefault(str(alert["window_id"]), []).append(alert)
    return grouped




def _window_closed(alert: dict[str, Any], now: datetime, settle_delay_seconds: float) -> bool:
    """Return whether a timestamped detector window is safe to score."""
    raw = str(alert.get("window_id", "")).rsplit(":", 1)[-1]
    try:
        start = datetime.fromtimestamp(int(raw), tz=timezone.utc)
    except (TypeError, ValueError, OSError, OverflowError):
        # Explicit alerts without an epoch suffix are already closed upstream.
        return True
    seconds = alert.get("window_seconds", 0)
    if isinstance(seconds, bool) or not isinstance(seconds, (int, float)) or seconds < 0:
        return True
    return (now - start).total_seconds() >= float(seconds) + settle_delay_seconds


def _closed(alerts: list[dict[str, Any]], settle_delay_seconds: float, now: datetime | None = None) -> list[dict[str, Any]]:
    if settle_delay_seconds < 0:
        raise ValueError("settle_delay_seconds must be non-negative")
    current = now or datetime.now(timezone.utc)
    return [alert for alert in alerts if _window_closed(alert, current, settle_delay_seconds)]

def _load_checkpoint_scores(path: Path | None) -> dict[str, int]:
    if path is None:
        return {}
    value = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(value, dict):
        raise ValueError("checkpoint score map must be a JSON object")
    out: dict[str, int] = {}
    for key, score in value.items():
        if not isinstance(key, str) or not key:
            raise ValueError("checkpoint score map keys must be non-empty strings")
        if isinstance(score, bool) or not isinstance(score, int) or score < 0:
            raise ValueError(f"checkpoint score for {key} must be a non-negative integer")
        out[key] = score
    return out


def run_once(
    store: PenaltyStore,
    campaign_id: str,
    team_id: str,
    *,
    business_logs: list[Path] | None = None,
    telemetry_events: list[Path] | None = None,
    checkpoint_id: str | None = None,
    checkpoint_score: int | None = None,
    checkpoint_scores: dict[str, int] | None = None,
    competition_base_score: int | None = None,
    finalize: bool = False,
    settle_delay_seconds: float = 0.0,
    now: datetime | None = None,
    unattributed_output: Path | None = None,
) -> list[dict[str, Any]]:
    updates: list[dict[str, Any]] = []
    checkpoint_scores = checkpoint_scores or {}
    effective_settle_delay = 0.0 if finalize else settle_delay_seconds
    if business_logs:
        if checkpoint_id is None and checkpoint_score is not None:
            raise ValueError("checkpoint_score requires checkpoint_id")
        result = analyze_logs(business_logs)
        grouped, unattributed = _split_checkpoint_alerts(
            _closed(result["alerts"], effective_settle_delay, now), checkpoint_id
        )
        _write_unattributed(unattributed_output, unattributed)
        checkpoint_ids = {key[0] for key in grouped}
        if len(checkpoint_ids) > 1 and not checkpoint_scores:
            raise ValueError("multiple checkpoint ids require --checkpoint-scores")
        for (alert_checkpoint, window_id), alerts in grouped.items():
            score = checkpoint_scores.get(alert_checkpoint, checkpoint_score)
            if score is None:
                raise ValueError(f"missing checkpoint score for {alert_checkpoint}")
            _, update = store.apply(
                campaign_id,
                team_id,
                alerts=alerts,
                window_id=window_id,
                scope="checkpoint",
                checkpoint_id=alert_checkpoint,
                checkpoint_score=score,
                finalize=finalize,
            )
            updates.append(update)
    if telemetry_events:
        result = analyze_events(telemetry_events)
        for window_id, alerts in _by_window(_closed(result["alerts"], effective_settle_delay, now)).items():
            _, update = store.apply(
                campaign_id,
                team_id,
                alerts=alerts,
                window_id=window_id,
                scope="competition",
                competition_base_score=competition_base_score,
                finalize=finalize,
            )
            updates.append(update)
    return updates


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--state", type=Path, required=True)
    parser.add_argument("--campaign-id", required=True)
    parser.add_argument("--team-id", required=True)
    parser.add_argument("--business-log", type=Path, action="append", default=[])
    parser.add_argument("--telemetry-event", type=Path, action="append", default=[])
    parser.add_argument("--export-url", action="append", default=[], help="gateway observation export URL; may be repeated")
    parser.add_argument("--export-state", type=Path, help="cursor/cache state for --export-url")
    parser.add_argument("--export-output-dir", type=Path, help="normalized JSONL directory for --export-url")
    parser.add_argument("--checkpoint-id", help="fallback only when source events carry no checkpoint id")
    parser.add_argument("--checkpoint-score", type=int, help="fallback score for --checkpoint-id")
    parser.add_argument("--checkpoint-scores", type=Path, help="JSON object mapping each checkpoint/flag id to its base score")
    parser.add_argument("--competition-base-score", type=int)
    parser.add_argument("--interval", type=float, default=30.0)
    parser.add_argument("--timeout", type=float, default=30.0)
    parser.add_argument("--export-token-env", default="SYSFIELD_OBSERVATION_EXPORT_TOKEN")
    parser.add_argument("--settle-delay", type=float, default=60.0, help="seconds after a detector window ends before scoring it")
    parser.add_argument("--unattributed-output", type=Path, help="JSONL quarantine for business alerts without checkpoint identity")
    parser.add_argument("--once", action="store_true")
    parser.add_argument("--finalize", action="store_true")
    args = parser.parse_args()
    if args.interval <= 0 or args.timeout <= 0 or args.settle_delay < 0:
        parser.error("--interval and --timeout must be positive; --settle-delay must be non-negative")
    if args.export_url and (args.export_state is None or args.export_output_dir is None):
        parser.error("--export-state and --export-output-dir are required with --export-url")
    if not args.business_log and not args.telemetry_event and not args.export_url:
        parser.error("provide --business-log/--telemetry-event or --export-url")
    scores = _load_checkpoint_scores(args.checkpoint_scores)
    export_cache = None
    if args.export_url:
        export_cache = ExportCache(
            args.export_state,
            args.export_output_dir,
            transport=HttpExportTransport(args.timeout, os.environ.get(args.export_token_env, "")),
        )

    store = PenaltyStore(args.state)
    unattributed_output = args.unattributed_output or args.state.with_suffix(".unattributed.jsonl")
    while True:
        exported: list[Path] = []
        if export_cache:
            exported = export_cache.pull_once(args.export_url)
        logs = [*args.business_log, *exported]
        telemetry = [*args.telemetry_event, *exported]
        run_once(
            store,
            args.campaign_id,
            args.team_id,
            business_logs=logs,
            telemetry_events=telemetry,
            checkpoint_id=args.checkpoint_id,
            checkpoint_score=args.checkpoint_score,
            checkpoint_scores=scores,
            competition_base_score=args.competition_base_score,
            finalize=args.finalize,
            settle_delay_seconds=args.settle_delay,
            unattributed_output=unattributed_output,
        )
        if args.once:
            return 0
        time.sleep(args.interval)


if __name__ == "__main__":
    raise SystemExit(main())
