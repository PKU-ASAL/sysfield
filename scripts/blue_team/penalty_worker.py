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
import logging
import math
import os
import time
from bisect import bisect_left
from collections import defaultdict
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from .business_rules import LogEvent, _checkpoint_id, analyze_log_events, analyze_logs, iter_log_events
from .export_client import ExportCache, ExportError, HttpExportTransport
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


def _snapshot_time(value: Any) -> datetime:
    if not isinstance(value, str):
        raise ValueError("submission snapshot timestamps must be RFC3339 strings")
    timestamp = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if timestamp.tzinfo is None:
        raise ValueError("submission snapshot timestamps must include a timezone")
    return timestamp


def _settle_submissions(
    store: PenaltyStore, campaign_id: str, team_id: str, snapshot: dict[str, Any],
    paths: list[Path], scores: dict[str, int], now: datetime, unattributed_output: Path | None,
    settle_delay_seconds: float, submission_team_id: str,
) -> list[dict[str, Any]]:
    if (snapshot.get("campaign_id"), snapshot.get("team_id")) != (campaign_id, submission_team_id):
        raise ValueError("submission snapshot belongs to a different campaign/team")
    assignment, generation = snapshot.get("assignment_id"), snapshot.get("generation")
    if not isinstance(assignment, str) or not assignment or type(generation) is not int or generation < 0:
        raise ValueError("submission snapshot requires an assignment_id and a non-negative generation")
    opened = _snapshot_time(snapshot.get("opened_at"))
    scope = {"campaign_id": campaign_id, "assignment_id": assignment, "generation": generation}
    items = snapshot.get("items")
    if not isinstance(items, list) or any(not isinstance(item, dict) for item in items):
        raise ValueError("submission snapshot items must be an array of objects")
    first: dict[str, tuple[datetime, str]] = {}
    for item in items:
        if (item.get("result") != "correct" or item.get("team_id") != submission_team_id
                or any(item.get(key) != value for key, value in scope.items())):
            continue
        objective, submission_id = item.get("objective_key"), item.get("id")
        if not isinstance(objective, str) or not objective or not isinstance(submission_id, str) or not submission_id:
            raise ValueError("successful submission requires an objective_key and id")
        submitted = _snapshot_time(item.get("occurred_at"))
        if submitted <= opened:
            raise ValueError("successful submission must follow environment opening")
        marker = (submitted, submission_id)
        if objective not in first or marker < first[objective]:
            first[objective] = marker
    submissions = sorted((at, submission_id, objective) for objective, (at, submission_id) in first.items() if at <= now)
    times = [at for at, _, _ in submissions]
    if any(left == right for left, right in zip(times, times[1:])):
        raise ValueError("distinct objectives have the same submission timestamp")

    ledger = store.load(campaign_id, team_id)
    locks = {key: row["submission_lock"] for key, row in ledger["checkpoints"].items() if "submission_lock" in row}
    latest_lock = opened
    for objective, lock in locks.items():
        if lock["assignment_id"] != assignment or lock["generation"] > generation:
            raise ValueError("submission snapshot conflicts with the locked assignment/generation")
        if lock["generation"] == generation:
            locked_at = _snapshot_time(lock["submitted_at"])
            if first.get(objective) != (locked_at, lock["submission_id"]):
                raise ValueError("submission snapshot changed a locked submission")
            latest_lock = max(latest_lock, locked_at)
    pending = {objective: at for at, _, objective in submissions if objective not in locks}
    if any(at <= latest_lock for at in pending.values()):
        raise ValueError("submission snapshot inserted a boundary before a locked submission")
    if not pending.keys() <= scores.keys():
        raise ValueError(f"missing checkpoint scores: {sorted(pending.keys() - scores.keys())}")
    for objective, entry in ledger["checkpoints"].items():
        if objective in scores and objective not in locks and entry["base_score"] != scores[objective]:
            raise ValueError(f"checkpoint base score changed: {objective}")

    partitions: dict[tuple[str, int], list[LogEvent]] = defaultdict(list)
    unattributed: list[LogEvent] = []
    for row in iter_log_events(paths, occurrence_only=True):
        _, event, record, timestamp = row
        if timestamp is None or not opened < timestamp <= now:
            continue
        attribution = event.get("attribution")
        sources = (event, record, attribution) if isinstance(attribution, dict) else (event, record)
        if any(key in source and source[key] is not None and source[key] != value
               for source in sources for key, value in scope.items()):
            continue
        stage = bisect_left(times, timestamp)
        explicit = _checkpoint_id(event, record)
        if explicit is not None:
            if explicit in scores and explicit not in locks and timestamp <= pending.get(explicit, now):
                partitions[explicit, stage].append(row)
        elif stage < len(submissions):
            objective = submissions[stage][2]
            if objective in pending:
                partitions[objective, stage].append(row)
        elif unattributed_output:
            unattributed.append(row)

    alerts_by_objective: dict[str, list[dict[str, Any]]] = defaultdict(list)
    for (objective, stage), rows in partitions.items():
        stage_id = submissions[stage][1] if stage < len(submissions) else "open"
        result = analyze_log_events(rows, checkpoint_id=objective, window_prefix=f"submission:{stage_id}:")
        alerts = result["alerts"]
        if objective not in pending:
            alerts = _closed(alerts, settle_delay_seconds, now)
        alerts_by_objective[objective].extend(alerts)
    if unattributed:
        _write_unattributed(unattributed_output, analyze_log_events(unattributed)["alerts"])

    updates = []
    for submitted_at, submission_id, objective in submissions:
        if objective not in pending:
            continue
        lock = None
        if (now - submitted_at).total_seconds() >= settle_delay_seconds:
            lock = {"assignment_id": assignment, "generation": generation,
                    "submission_id": submission_id, "submitted_at": submitted_at.isoformat()}
        _, update = store.apply(
            campaign_id, team_id, scope="checkpoint", checkpoint_id=objective,
            checkpoint_score=scores[objective], window_id=f"submission:{submission_id}",
            alerts=alerts_by_objective[objective], replace_checkpoint_alerts=True,
            submission_lock=lock,
        )
        updates.append(update)
    for objective in sorted(alerts_by_objective.keys() - pending.keys()):
        alerts = alerts_by_objective[objective]
        if not alerts and objective not in ledger["checkpoints"]:
            continue
        _, update = store.apply(
            campaign_id, team_id, scope="checkpoint", checkpoint_id=objective,
            checkpoint_score=scores[objective], window_id="tagged:provisional",
            alerts=alerts, replace_checkpoint_alerts=True,
        )
        updates.append(update)
    return updates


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
    submission_snapshot: dict[str, Any] | None = None,
    submission_team_id: str | None = None,
) -> list[dict[str, Any]]:
    updates: list[dict[str, Any]] = []
    checkpoint_scores = checkpoint_scores or {}
    if not math.isfinite(settle_delay_seconds) or settle_delay_seconds < 0:
        raise ValueError("settle_delay_seconds must be finite and non-negative")
    effective_settle_delay = 0.0 if finalize else settle_delay_seconds
    if submission_snapshot is not None:
        if checkpoint_id is not None or checkpoint_score is not None:
            raise ValueError("submission attribution requires checkpoint scores and cannot use a fallback checkpoint")
        updates.extend(_settle_submissions(
            store, campaign_id, team_id, submission_snapshot, business_logs or [], checkpoint_scores,
            now or datetime.now(timezone.utc), unattributed_output, settle_delay_seconds,
            submission_team_id or team_id,
        ))
    elif business_logs:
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
    business_export = os.environ.get("BLUE_BUSINESS_LOG")
    parser.add_argument("--business-log", type=Path, action="append",
                        default=[Path(business_export)] if business_export else [],
                        help="normalized business JSONL file; may be repeated")
    parser.add_argument("--telemetry-event", type=Path, action="append", default=[])
    parser.add_argument("--export-url", action="append", default=[], help="gateway observation export URL; may be repeated")
    parser.add_argument("--export-state", type=Path, help="cursor/cache state for --export-url")
    parser.add_argument("--export-output-dir", type=Path, help="normalized JSONL directory for --export-url")
    parser.add_argument("--checkpoint-id", help="fallback only when source events carry no checkpoint id")
    parser.add_argument("--checkpoint-score", type=int, help="fallback score for --checkpoint-id")
    parser.add_argument("--checkpoint-scores", type=Path, help="JSON object mapping each checkpoint/flag id to its base score")
    parser.add_argument("--submission-state", type=Path, default=os.environ.get("BLUE_SUBMISSION_STATE") or None,
                        help="platform flag submission snapshot JSON, reloaded each poll")
    parser.add_argument("--submission-team-id", default=os.environ.get("BLUE_SUBMISSION_TEAM_ID") or None,
                        help="submitting team ID when different from the blue ledger team")
    parser.add_argument("--competition-base-score", type=int)
    parser.add_argument("--interval", type=float, default=30.0)
    parser.add_argument("--timeout", type=float, default=30.0)
    parser.add_argument("--export-token-env", default="SYSFIELD_OBSERVATION_EXPORT_TOKEN")
    parser.add_argument("--settle-delay", type=float, default=60.0,
                        help="seconds to wait after a detector window ends or a submitted Flag closes")
    parser.add_argument("--unattributed-output", type=Path, help="JSONL quarantine for business alerts without checkpoint identity")
    parser.add_argument("--once", action="store_true")
    parser.add_argument("--finalize", action="store_true")
    args = parser.parse_args()
    if (not all(map(math.isfinite, (args.interval, args.timeout, args.settle_delay)))
            or args.interval <= 0 or args.timeout <= 0 or args.settle_delay < 0):
        parser.error("--interval and --timeout must be positive; --settle-delay must be non-negative")
    if args.export_url and (args.export_state is None or args.export_output_dir is None):
        parser.error("--export-state and --export-output-dir are required with --export-url")
    if not args.business_log and not args.telemetry_event and not args.export_url:
        parser.error("provide --business-log/--telemetry-event or --export-url")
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
        # A pull started before the grace period ends may reflect an older archive.
        business_now = datetime.now(timezone.utc)
        exported: list[Path] = []
        export_failed = False
        if export_cache:
            try:
                pull = export_cache.pull_complete if args.submission_state else export_cache.pull_once
                exported = pull(args.export_url)
            except (ExportError, OSError, ValueError) as exc:
                logging.error("Observation export failed: %s", exc)
                export_failed = True
        failed = export_failed
        if not export_failed:
            try:
                snapshot = None
                if args.submission_state is not None:
                    snapshot = json.loads(args.submission_state.read_text(encoding="utf-8"))
                    if not isinstance(snapshot, dict):
                        raise ValueError("submission snapshot must be a JSON object")
                run_once(
                    store, args.campaign_id, args.team_id,
                    business_logs=[*args.business_log, *exported],
                    checkpoint_id=args.checkpoint_id, checkpoint_score=args.checkpoint_score,
                    checkpoint_scores=_load_checkpoint_scores(args.checkpoint_scores),
                    finalize=args.finalize, settle_delay_seconds=args.settle_delay, now=business_now,
                    unattributed_output=unattributed_output, submission_snapshot=snapshot,
                    submission_team_id=args.submission_team_id,
                )
            except (ValueError, OSError) as exc:
                logging.error("Business settlement skipped: %s", exc)
                failed = True
        try:
            run_once(
                store, args.campaign_id, args.team_id,
                telemetry_events=[*args.telemetry_event, *exported],
                competition_base_score=args.competition_base_score,
                finalize=args.finalize and not export_failed, settle_delay_seconds=args.settle_delay,
            )
        except (ValueError, OSError) as exc:
            logging.error("Telemetry settlement failed: %s", exc)
            failed = True
        if args.once:
            return int(failed)
        time.sleep(args.interval)


if __name__ == "__main__":
    raise SystemExit(main())
