#!/usr/bin/env python3
"""Versioned blue-team penalty ledger.

The rule detectors produce alerts; this module is the small integration
contract used by the scoreboard.  Business alerts belong to one checkpoint
(usually a flag), while telemetry behavior is accumulated for the whole
competition and settled once at finalization.

The ledger is deliberately JSON and stdlib-only so the same contract can be
used by a scheduled worker, a platform poller, and an export job.  A version
changes only when an effective deduction changes.  Evidence and window
snapshots are still retained when the score is unchanged.
"""

from __future__ import annotations

import argparse
import copy
import hashlib
import json
import os
import tempfile
import threading
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any
from urllib.parse import parse_qs, urlparse

from .alert_scoring import load_policy, score_alerts


SCHEMA = "sysfield.blue-penalty-ledger.v1"
CONTRACT_VERSION = "sysfield.blue-penalty-contract.v1"
SCOPES = {"checkpoint", "competition"}
BUSINESS_CATEGORIES = {"scan", "poc", "honeypot"}

# Reason codes are part of the public contract.  Text is intentionally fixed
# so a later policy edit cannot silently change the explanation of an old row.
REASON_TEXT = {
    "scan": "扫描有效窗口达到 {count} 个，超过 {threshold} 个阈值",
    "poc": "POC 有效窗口达到 {count} 个，超过 {threshold} 个阈值",
    "honeypot": "命中蜜罐有效事件 {count} 个，超过 {threshold} 个阈值",
    "behavior": "累计行为加权告警达到 {count}，超过 {threshold} 个阈值",
}


def _now() -> str:
    return datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")


def _json_digest(value: object) -> str:
    return hashlib.sha256(json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


def _require_string(value: object, name: str) -> str:
    if not isinstance(value, str) or not value.strip():
        raise ValueError(f"{name} must be a non-empty string")
    return value


def _number(value: object, name: str, *, minimum: float = 0) -> float:
    if isinstance(value, bool) or not isinstance(value, (int, float)) or value < minimum:
        raise ValueError(f"{name} must be a number >= {minimum}")
    return float(value)


def _scope_for_alert(alert: dict[str, Any]) -> str:
    category = alert.get("category")
    return "competition" if category == "behavior" and alert.get("source") == "telemetry" else "checkpoint"


def _reason_rows(result: dict[str, Any], policy: dict[str, Any], scope: str, checkpoint_id: str | None) -> dict[str, dict[str, Any]]:
    reasons: dict[str, dict[str, Any]] = {}
    for row in result["penalties"]:
        if row["penalty"] <= 0:
            continue
        category = row["category"]
        config = policy["categories"][category]
        threshold = max((item for item in config["thresholds"] if row["effective_count"] >= item["min"]), key=lambda item: item["min"])
        code = f"{scope}.{category}.threshold_{threshold['min']}"
        reasons[code] = {
            "code": code,
            "scope": scope,
            "category": category,
            "checkpoint_id": checkpoint_id,
            "penalty_ratio": round(float(row["penalty"]), 6),
            "effective_count": row["effective_count"],
            "threshold": threshold["min"],
            "reason": REASON_TEXT[category].format(count=row["effective_count"], threshold=threshold["min"]),
        }
    return reasons


def new_ledger(campaign_id: str, team_id: str) -> dict[str, Any]:
    _require_string(campaign_id, "campaign_id")
    _require_string(team_id, "team_id")
    return {
        "schema": SCHEMA,
        "contract_version": CONTRACT_VERSION,
        "campaign_id": campaign_id,
        "team_id": team_id,
        "version": 0,
        "updated_at": _now(),
        "checkpoints": {},
        "competition": {
            "alerts": [],
            "windows": {},
            "penalty_ratio": 0.0,
            "base_score": None,
            "adjusted_score": None,
            "finalized": False,
            "reasons": {},
        },
        "total_penalty_ratio": 0.0,
    }


def _validate_alerts(alerts: object) -> list[dict[str, Any]]:
    if not isinstance(alerts, list):
        raise ValueError("alerts must be an array")
    out: list[dict[str, Any]] = []
    for index, alert in enumerate(alerts):
        if not isinstance(alert, dict):
            raise ValueError(f"alerts[{index}] must be an object")
        row = copy.deepcopy(alert)
        if not isinstance(row.get("id"), str) or not row["id"]:
            raise ValueError(f"alerts[{index}].id must be non-empty")
        out.append(row)
    return out


def _append_unique(existing: list[dict[str, Any]], incoming: list[dict[str, Any]]) -> list[dict[str, Any]]:
    """Merge alert snapshots while allowing a still-open window to grow.

    Rule alert IDs identify a logical category/source/window/dedup identity, so
    a later replay may legitimately contain a larger occurrence count or more
    evidence references.  Identity fields remain immutable; the newest
    deterministic snapshot replaces the previous one.
    """
    immutable = ("id", "source", "category", "window_id", "dedup_key", "checkpoint_id", "rule_id")
    by_id = {row["id"]: row for row in existing}
    for row in incoming:
        prior = by_id.get(row["id"])
        if prior is not None:
            for key in immutable:
                if prior.get(key) != row.get(key):
                    raise ValueError(f"alert id {row['id']} changed immutable field {key}")
        by_id[row["id"]] = row
    return [by_id[key] for key in sorted(by_id)]


def _sum_penalties(ledger: dict[str, Any]) -> float:
    checkpoint = sum(float(row.get("penalty_ratio", 0)) for row in ledger["checkpoints"].values())
    behavior = float(ledger["competition"].get("penalty_ratio", 0))
    return round(checkpoint + behavior, 6)


def _score_projection(ledger: dict[str, Any]) -> tuple[Any, ...]:
    """Values visible to the B榜 consumer that require a new version."""
    checkpoints = tuple(
        (key, value.get("penalty_ratio"), value.get("adjusted_score"), value.get("finalized"),
         "submission_lock" in value, tuple(sorted(value.get("reasons", {}))))
        for key, value in sorted(ledger["checkpoints"].items())
    )
    competition = ledger["competition"]
    return (
        round(float(ledger.get("total_penalty_ratio", 0)), 6),
        checkpoints,
        competition.get("penalty_ratio"),
        competition.get("adjusted_score"),
        competition.get("finalized"),
        tuple(sorted(competition.get("reasons", {}))),
    )


def apply_window(
    ledger: dict[str, Any],
    *,
    alerts: list[dict[str, Any]],
    window_id: str,
    scope: str,
    policy: dict[str, Any] | None = None,
    checkpoint_id: str | None = None,
    checkpoint_score: int | None = None,
    competition_base_score: int | None = None,
    finalize: bool = False,
    submission_lock: dict[str, Any] | None = None,
    replace_checkpoint_alerts: bool = False,
) -> tuple[dict[str, Any], dict[str, Any]]:
    """Merge one closed alert window and return ``(ledger, update)``.

    ``scope=checkpoint`` requires a checkpoint id and accepts business alerts.
    A submission lock finalizes the checkpoint with this merge and makes later
    applies to it no-ops. Alerts keep their own detector window IDs for scoring.
    ``scope=competition`` accepts telemetry behavior alerts and accumulates all
    windows for this team. A caller may send a complete cumulative alert list
    or only the new window; alert IDs make both forms idempotent.
    """
    if scope not in SCOPES:
        raise ValueError("scope must be checkpoint or competition")
    if ledger.get("schema") != SCHEMA:
        raise ValueError("invalid penalty ledger schema")
    if scope == "checkpoint":
        _require_string(checkpoint_id, "checkpoint_id")
        existing = ledger["checkpoints"].get(checkpoint_id)
        if existing is not None and "submission_lock" in existing:
            return ledger, {
                "schema": SCHEMA,
                "contract_version": CONTRACT_VERSION,
                "version": ledger["version"],
                "changed": False,
                "total_penalty_ratio": ledger["total_penalty_ratio"],
                "scope": scope,
                "checkpoint_id": checkpoint_id,
                "score": existing["adjusted_score"],
                "penalty_ratio": existing["penalty_ratio"],
                "reasons": copy.deepcopy(existing["reasons"]),
                "finalized": existing["finalized"],
            }
        if checkpoint_score is None or isinstance(checkpoint_score, bool) or not isinstance(checkpoint_score, int) or checkpoint_score < 0:
            raise ValueError("checkpoint_score must be a non-negative integer")
    _require_string(window_id, "window_id")
    if submission_lock is not None and (scope != "checkpoint" or not isinstance(submission_lock, dict)):
        raise ValueError("submission_lock must be an object for checkpoint scope")
    if replace_checkpoint_alerts and scope != "checkpoint":
        raise ValueError("replacing alerts requires checkpoint scope")
    if competition_base_score is not None and (isinstance(competition_base_score, bool) or not isinstance(competition_base_score, int) or competition_base_score < 0):
        raise ValueError("competition_base_score must be a non-negative integer")
    policy = policy or load_policy()
    incoming = _validate_alerts(alerts)
    for index, alert in enumerate(incoming):
        actual_scope = _scope_for_alert(alert)
        if actual_scope != scope:
            raise ValueError(f"alerts[{index}] belongs to {actual_scope}, not {scope}")
        if scope == "checkpoint" and alert.get("category") not in BUSINESS_CATEGORIES:
            raise ValueError("checkpoint alerts must be business scan, poc or honeypot alerts")
        if scope == "checkpoint":
            alert_checkpoint = alert.get("checkpoint_id", checkpoint_id)
            if alert_checkpoint != checkpoint_id:
                raise ValueError(f"alerts[{index}].checkpoint_id does not match checkpoint_id")
    next_ledger = copy.deepcopy(ledger)
    before_projection = _score_projection(next_ledger)
    if scope == "checkpoint":
        entry = next_ledger["checkpoints"].setdefault(checkpoint_id, {
            "checkpoint_id": checkpoint_id,
            "base_score": checkpoint_score,
            "alerts": [],
            "windows": {},
            "penalty_ratio": 0.0,
            "adjusted_score": checkpoint_score,
            "reasons": {},
            "finalized": False,
        })
        if entry["base_score"] != checkpoint_score:
            raise ValueError("checkpoint_score cannot change after the first window")
        if replace_checkpoint_alerts:
            entry["alerts"] = []
            entry["windows"] = {}
        entry["alerts"] = _append_unique(entry["alerts"], incoming)
        entry["windows"][window_id] = {
            "window_id": window_id,
            "alert_ids": sorted(alert["id"] for alert in incoming),
            "closed_at": _now(),
        }
        result = score_alerts(entry["alerts"], policy)
        entry["penalty_ratio"] = result["total_penalty"]
        entry["adjusted_score"] = max(0, round(entry["base_score"] * (1 - entry["penalty_ratio"])))
        entry["reasons"] = _reason_rows(result, policy, scope, checkpoint_id)
        if submission_lock is not None:
            entry["submission_lock"] = copy.deepcopy(submission_lock)
        entry["finalized"] = bool(finalize) or submission_lock is not None
        update = {"scope": scope, "checkpoint_id": checkpoint_id, "score": entry["adjusted_score"], "penalty_ratio": entry["penalty_ratio"], "reasons": entry["reasons"], "scoring": result}
    else:
        entry = next_ledger["competition"]
        entry["alerts"] = _append_unique(entry["alerts"], incoming)
        entry["windows"][window_id] = {
            "window_id": window_id,
            "alert_ids": sorted(alert["id"] for alert in incoming),
            "closed_at": _now(),
        }
        if competition_base_score is not None:
            if entry["base_score"] not in (None, competition_base_score):
                raise ValueError("competition_base_score cannot change after it is set")
            entry["base_score"] = competition_base_score
        result = score_alerts(entry["alerts"], policy)
        # score_alerts includes business categories as zero when only behavior
        # alerts are supplied.  The behavior row is the competition deduction.
        behavior_row = next(row for row in result["penalties"] if row["category"] == "behavior")
        entry["penalty_ratio"] = behavior_row["penalty"]
        entry["adjusted_score"] = (
            None
            if entry["base_score"] is None or not finalize
            else max(0, round(entry["base_score"] * (1 - entry["penalty_ratio"])))
        )
        entry["reasons"] = _reason_rows({**result, "penalties": [behavior_row]}, policy, scope, None)
        entry["finalized"] = bool(finalize)
        update = {"scope": scope, "score": entry["adjusted_score"], "penalty_ratio": entry["penalty_ratio"], "reasons": entry["reasons"], "finalized": entry["finalized"], "scoring": result}
    next_ledger["total_penalty_ratio"] = _sum_penalties(next_ledger)
    after_penalty = next_ledger["total_penalty_ratio"]
    changed = before_projection != _score_projection(next_ledger)
    if changed:
        next_ledger["version"] = int(next_ledger.get("version", 0)) + 1
    next_ledger["updated_at"] = _now()
    update.update({"schema": SCHEMA, "contract_version": CONTRACT_VERSION, "version": next_ledger["version"], "changed": changed, "total_penalty_ratio": after_penalty})
    return next_ledger, update


class PenaltyStore:
    """Atomic file store suitable for one scheduled worker and pollers."""

    def __init__(self, path: Path):
        self.path = path
        self._lock = threading.RLock()

    def load(self, campaign_id: str, team_id: str) -> dict[str, Any]:
        with self._lock:
            if not self.path.exists():
                return new_ledger(campaign_id, team_id)
            value = json.loads(self.path.read_text(encoding="utf-8"))
            if value.get("campaign_id") != campaign_id or value.get("team_id") != team_id:
                raise ValueError("state file belongs to a different campaign/team")
            return value

    def apply(self, campaign_id: str, team_id: str, **kwargs: Any) -> tuple[dict[str, Any], dict[str, Any]]:
        with self._lock:
            ledger = self.load(campaign_id, team_id)
            updated, result = apply_window(ledger, **kwargs)
            if updated is ledger:
                return updated, result
            self.path.parent.mkdir(parents=True, exist_ok=True)
            fd, name = tempfile.mkstemp(prefix=self.path.name + ".", dir=self.path.parent, text=True)
            try:
                with os.fdopen(fd, "w", encoding="utf-8") as stream:
                    json.dump(updated, stream, ensure_ascii=False, indent=2)
                    stream.write("\n")
                    stream.flush()
                    os.fsync(stream.fileno())
                os.replace(name, self.path)
            finally:
                if os.path.exists(name):
                    os.unlink(name)
            return updated, result

    def export(self) -> dict[str, Any]:
        with self._lock:
            if not self.path.exists():
                raise FileNotFoundError(self.path)
            return json.loads(self.path.read_text(encoding="utf-8"))


class _Handler(BaseHTTPRequestHandler):
    store: PenaltyStore
    campaign_id: str
    team_id: str

    def _write(self, status: int, value: dict[str, Any]) -> None:
        payload = json.dumps(value, ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def do_GET(self) -> None:  # noqa: N802
        parsed = urlparse(self.path)
        if parsed.path not in {"/v1/blue/penalty", "/v1/blue/penalty/export"}:
            self._write(404, {"error": "not_found"})
            return
        try:
            value = self.store.export()
        except FileNotFoundError:
            value = new_ledger(self.campaign_id, self.team_id)
        query = parse_qs(parsed.query)
        requested = query.get("version", [None])[0]
        try:
            requested_version = None if requested is None else int(requested)
        except ValueError:
            self._write(400, {"error": "invalid_version"})
            return
        value["changed"] = requested_version is None or requested_version != value["version"]
        self._write(200, value)

    def do_POST(self) -> None:  # noqa: N802
        if urlparse(self.path).path != "/v1/blue/penalty/windows":
            self._write(404, {"error": "not_found"})
            return
        try:
            length = int(self.headers.get("Content-Length", "0"))
            body = json.loads(self.rfile.read(length))
            if not isinstance(body, dict):
                raise ValueError("request body must be an object")
            updated, result = self.store.apply(self.campaign_id, self.team_id, **body)
            self._write(200, {"ledger": updated, "update": result})
        except (TypeError, ValueError, KeyError, json.JSONDecodeError) as exc:
            self._write(400, {"error": "invalid_request", "detail": str(exc)})
        except FileNotFoundError:
            self._write(500, {"error": "state_unavailable"})

    def log_message(self, _format: str, *_args: object) -> None:
        return


def serve(path: Path, campaign_id: str, team_id: str, host: str = "127.0.0.1", port: int = 39910) -> None:
    store = PenaltyStore(path)
    handler = type("PenaltyHandler", (_Handler,), {"store": store, "campaign_id": campaign_id, "team_id": team_id})
    ThreadingHTTPServer((host, port), handler).serve_forever()


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--state", type=Path, required=True)
    parser.add_argument("--campaign-id", required=True)
    parser.add_argument("--team-id", required=True)
    parser.add_argument("--listen", default="127.0.0.1:39910")
    args = parser.parse_args()
    host, port_text = args.listen.rsplit(":", 1)
    serve(args.state, args.campaign_id, args.team_id, host, int(port_text))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
