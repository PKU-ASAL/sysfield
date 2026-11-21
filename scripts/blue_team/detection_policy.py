#!/usr/bin/env python3
"""Score normalized blue-team alerts for a whole competition question.

This module deliberately has a smaller contract than command-level evidence
scorers.  Business logs and telemetry behavior analysis produce alerts; this
module deduplicates those alerts and applies the published percentage policy.
Red-session correlation is accepted as an audit input but is never scorable.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import math
from pathlib import Path
from typing import Any


POLICY = Path(__file__).with_name("alert-scoring-policy.v1.json")
COMPETITION_POLICY = Path(__file__).with_name("alert-scoring-policy.v2.json")
LEGACY_POLICY_SCHEMA = "sysfield.blue-alert-scoring-policy.v1"
COMPETITION_POLICY_SCHEMA = "sysfield.blue-alert-scoring-policy.v2"
COMPETITION_CAP = 0.6
SCHEMA = "sysfield.blue-alert-score.v1"
SOURCES = {"business", "telemetry", "red_session_correlation"}
CATEGORIES = {"scan", "poc", "honeypot", "behavior"}
SEVERITIES = {"low", "medium", "high", "critical"}
FLAG_ATTRIBUTION_KEYS = {"checkpoint_id", "flag_id", "flag_key", "objective_key", "submission_id", "submission_lock"}


def validate_no_flag_attribution(value: object) -> None:
    if isinstance(value, dict):
        if FLAG_ATTRIBUTION_KEYS.intersection(value):
            raise ValueError("v2 competition inputs cannot include checkpoint or Flag attribution")
        for child in value.values():
            validate_no_flag_attribution(child)
    elif isinstance(value, (list, tuple)):
        for child in value:
            validate_no_flag_attribution(child)


def _number(value: object, name: str, *, minimum: float = 0.0) -> float:
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        raise ValueError(f"{name} must be a number")
    if not math.isfinite(float(value)) or value < minimum:
        raise ValueError(f"{name} must be >= {minimum}")
    return float(value)


def validate_policy(policy: dict[str, Any]) -> None:
    schema = policy.get("schema")
    if schema not in (LEGACY_POLICY_SCHEMA, COMPETITION_POLICY_SCHEMA):
        raise ValueError("invalid alert scoring policy schema")
    _number(policy.get("global_cap"), "global_cap")
    if not 0 < policy["global_cap"] <= 1:
        raise ValueError("global_cap must be in (0,1]")
    if schema == COMPETITION_POLICY_SCHEMA:
        if policy["global_cap"] != COMPETITION_CAP:
            raise ValueError(f"v2 global_cap must be {COMPETITION_CAP}")
        if not 0 < _number(policy.get("business_cap"), "business_cap") <= COMPETITION_CAP:
            raise ValueError("business_cap must be positive and within the competition cap")
    categories = policy.get("categories")
    if not isinstance(categories, dict) or set(categories) != CATEGORIES:
        raise ValueError("policy categories must contain scan, poc, honeypot and behavior")
    for category, config in categories.items():
        if not isinstance(config, dict):
            raise ValueError(f"{category} policy must be an object")
        cap = _number(config.get("cap"), f"{category}.cap")
        if cap > policy["global_cap"]:
            raise ValueError(f"{category}.cap exceeds global_cap")
        window_seconds = config.get("window_seconds")
        if isinstance(window_seconds, bool) or not isinstance(window_seconds, int) or window_seconds <= 0:
            raise ValueError(f"{category}.window_seconds must be a positive integer")
        thresholds = config.get("thresholds")
        if not isinstance(thresholds, list) or not thresholds:
            raise ValueError(f"{category}.thresholds must be non-empty")
        previous = -1
        for threshold in thresholds:
            if not isinstance(threshold, dict) or set(threshold) != {"min", "penalty"}:
                raise ValueError(f"invalid {category} threshold")
            minimum = threshold["min"]
            if isinstance(minimum, bool) or not isinstance(minimum, int) or minimum <= previous:
                raise ValueError(f"{category} thresholds must be increasing integers")
            previous = minimum
            penalty = _number(threshold["penalty"], f"{category}.threshold.penalty")
            if penalty > cap:
                raise ValueError(f"{category} threshold exceeds category cap")
        if category == "behavior":
            weights = config.get("severity_weights")
            if not isinstance(weights, dict) or set(weights) != SEVERITIES:
                raise ValueError("behavior severity_weights are incomplete")
            for severity in SEVERITIES:
                if _number(weights[severity], f"behavior.severity_weights.{severity}") <= 0:
                    raise ValueError("behavior severity weights must be positive")


def load_policy(path: Path | None = None, *, competition_scope: bool = False) -> dict[str, Any]:
    path = path or (COMPETITION_POLICY if competition_scope else POLICY)
    policy = json.loads(path.read_text())
    validate_policy(policy)
    return policy


def resolve_policy(policy: dict[str, Any] | None, *, competition_scope: bool) -> dict[str, Any]:
    if policy is None:
        return load_policy(competition_scope=competition_scope)
    validate_policy(policy)
    expected = COMPETITION_POLICY_SCHEMA if competition_scope else LEGACY_POLICY_SCHEMA
    if policy["schema"] != expected:
        raise ValueError(f"scoring scope requires policy schema {expected}")
    return policy


def validate_alert(alert: dict[str, Any], index: int = 0, policy: dict[str, Any] | None = None) -> None:
    if not isinstance(alert, dict):
        raise ValueError(f"alerts[{index}] must be an object")
    required = {"id", "source", "category", "severity"}
    if not required <= set(alert):
        raise ValueError(f"alerts[{index}] is missing required fields")
    if not isinstance(alert["id"], str) or not alert["id"]:
        raise ValueError(f"alerts[{index}].id must be non-empty")
    if alert["source"] not in SOURCES:
        raise ValueError(f"alerts[{index}].source is invalid")
    if alert["category"] not in CATEGORIES:
        raise ValueError(f"alerts[{index}].category is invalid")
    if alert["source"] == "business" and alert["category"] not in {"scan", "poc", "honeypot"}:
        raise ValueError(f"alerts[{index}] business alerts must be scan, poc or honeypot")
    if alert["source"] == "telemetry" and alert["category"] != "behavior":
        raise ValueError(f"alerts[{index}] telemetry alerts must be behavior")
    if alert["severity"] not in SEVERITIES:
        raise ValueError(f"alerts[{index}].severity is invalid")
    if alert["source"] != "red_session_correlation":
        if not isinstance(alert.get("window_id"), str) or not alert["window_id"]:
            raise ValueError(f"alerts[{index}].window_id is required for scored alerts")
        if isinstance(alert.get("window_seconds"), bool) or not isinstance(alert.get("window_seconds"), int):
            raise ValueError(f"alerts[{index}].window_seconds is required for scored alerts")
        if not isinstance(alert.get("dedup_key"), str) or not alert["dedup_key"]:
            raise ValueError(f"alerts[{index}].dedup_key is required for scored alerts")
        if alert["window_seconds"] <= 0:
            raise ValueError(f"alerts[{index}].window_seconds must be positive")
        if policy is not None:
            expected_window = policy["categories"][alert["category"]]["window_seconds"]
            if alert["window_seconds"] != expected_window:
                raise ValueError(
                    f"alerts[{index}].window_seconds must be {expected_window} for {alert['category']}"
                )
    if "occurrence_count" in alert:
        count = alert["occurrence_count"]
        if isinstance(count, bool) or not isinstance(count, int) or count <= 0:
            raise ValueError(f"alerts[{index}].occurrence_count must be a positive integer")
    if "dedup_key" in alert and (not isinstance(alert["dedup_key"], str) or not alert["dedup_key"]):
        raise ValueError(f"alerts[{index}].dedup_key must be a non-empty string")


def _fallback_dedup_key(alert: dict[str, Any]) -> str:
    # Producers should provide a stable dedup_key.  The fallback keeps replay
    # deterministic without merging unrelated alerts that happen to share text.
    fields = {
        "source": alert["source"],
        "category": alert["category"],
        "rule_id": alert.get("rule_id"),
        "player_id": alert.get("player_id"),
        "target_id": alert.get("target_id"),
        "window_id": alert.get("window_id"),
        "id": alert["id"],
    }
    return hashlib.sha256(json.dumps(fields, sort_keys=True, ensure_ascii=False).encode()).hexdigest()


def _deduplicate(alerts: list[dict[str, Any]], policy: dict[str, Any]) -> tuple[list[dict[str, Any]], list[str]]:
    grouped: dict[tuple[str, str, str], dict[str, Any]] = {}
    ids: set[str] = set()
    duplicate_ids: list[str] = []
    severity_rank = {severity: rank for rank, severity in enumerate(("low", "medium", "high", "critical"))}
    for index, alert in enumerate(alerts):
        validate_alert(alert, index, policy)
        if alert["id"] in ids:
            raise ValueError(f"duplicate alert id: {alert['id']}")
        ids.add(alert["id"])
        key = alert.get("dedup_key") or _fallback_dedup_key(alert)
        identity = (alert["source"], alert["category"], key)
        current = grouped.get(identity)
        if current is None:
            current = dict(alert)
            current["dedup_key"] = key
            current["occurrence_count"] = int(alert.get("occurrence_count", 1))
            current["source_alert_ids"] = [alert["id"]]
            grouped[identity] = current
            continue
        duplicate_ids.append(alert["id"])
        current["occurrence_count"] += int(alert.get("occurrence_count", 1))
        current["source_alert_ids"].append(alert["id"])
        if severity_rank[alert["severity"]] > severity_rank[current["severity"]]:
            current["severity"] = alert["severity"]
    return list(grouped.values()), duplicate_ids


def _threshold_penalty(count: float, config: dict[str, Any]) -> float:
    penalty = 0.0
    for threshold in config["thresholds"]:
        if count >= threshold["min"]:
            penalty = float(threshold["penalty"])
        else:
            break
    return min(penalty, float(config["cap"]))


def penalties_from_counts(counts, policy, competition_scope):
    penalty_rows = []
    for key, count in counts.items():
        source, category = key.split(".", 1)
        config = policy["categories"][category]
        penalty = _threshold_penalty(count, config)
        penalty_rows.append({
            "source": source,
            "category": category,
            "effective_count": count,
            "cap": config["cap"],
            "penalty": penalty,
        })
    business_cap = float(policy["business_cap"] if competition_scope else policy["global_cap"])
    business = min(business_cap, sum(row["penalty"] for row in penalty_rows if row["source"] == "business"))
    behavior = next(row["penalty"] for row in penalty_rows if row["category"] == "behavior")
    if competition_scope:
        business, behavior = round(business, 6), round(behavior, 6)
    total = min(float(policy["global_cap"]), business + behavior)
    return penalty_rows, business, behavior, total


def score_alerts(
    alerts: list[dict[str, Any]], policy: dict[str, Any] | None = None, *, competition_scope: bool = False,
) -> dict[str, Any]:
    policy = resolve_policy(policy, competition_scope=competition_scope)
    if competition_scope:
        validate_no_flag_attribution(alerts)
    effective, duplicate_ids = _deduplicate(alerts, policy)
    counts: dict[str, float] = {f"business.{category}": 0 for category in ("scan", "poc", "honeypot")}
    counts["telemetry.behavior"] = 0.0
    excluded = {"red_session_correlation": 0}
    for alert in effective:
        source, category = alert["source"], alert["category"]
        if source == "red_session_correlation":
            excluded["red_session_correlation"] += 1
            continue
        key = f"{source}.{category}"
        if source == "telemetry":
            weights = policy["categories"]["behavior"]["severity_weights"]
            counts[key] += weights[alert["severity"]]
        else:
            counts[key] += 1

    penalty_rows, business, behavior, total = penalties_from_counts(counts, policy, competition_scope)
    return {
        "business_penalty_ratio": round(business, 6),
        "behavior_penalty_ratio": round(behavior, 6),
        "schema": SCHEMA,
        "status": "scored",
        "effective_alert_count": len(effective),
        "raw_alert_count": len(alerts),
        "counts": counts,
        "penalties": penalty_rows,
        "total_penalty": round(total, 6),
        "remaining_score_ratio": round(1.0 - total, 6),
        "excluded": excluded,
        "duplicate_alert_ids": duplicate_ids,
        "effective_alerts": effective,
        "policy_schema": policy["schema"],
        "scoring_notes": [
            "red_session_correlation is retained for audit but never contributes to penalty",
            "telemetry behavior counts use configured severity weights",
            "raw log/event volume is evidence; only effective deduplicated alerts are scored",
        ],
    }


def load_alerts(path: Path) -> list[dict[str, Any]]:
    text = path.read_text().strip()
    if not text:
        return []
    try:
        value = json.loads(text)
    except json.JSONDecodeError:
        return [json.loads(line) for line in text.splitlines() if line.strip()]
    if isinstance(value, dict):
        value = value.get("alerts")
    if not isinstance(value, list):
        raise ValueError("alert input must be an array or an object with an alerts array")
    return value


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--alerts", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--policy", type=Path)
    parser.add_argument("--competition-scope", action="store_true", help="use additive v2 competition scoring")
    args = parser.parse_args()
    policy = load_policy(args.policy) if args.policy is not None else None
    result = score_alerts(load_alerts(args.alerts), policy, competition_scope=args.competition_scope)
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n")
    print(json.dumps({"output": str(args.output), "total_penalty": result["total_penalty"],
                      "effective_alert_count": result["effective_alert_count"]}))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
