"""Pins the v2 competition scoring so that policy refactors cannot change a ratio silently."""
import json
from pathlib import Path

import pytest

from scripts.blue_team import detection_policy

WINDOWS = {"scan": 10, "poc": 30, "honeypot": 30, "behavior": 30}


def score(alerts, policy=None):
    return detection_policy.score_alerts(alerts, policy)


def alert(index, category="behavior", severity="high", source=None, dedup_key=None, **extra):
    source = source or ("telemetry" if category == "behavior" else "business")
    window = WINDOWS[category]
    return dict(id=f"{category}-{index}", source=source, category=category, severity=severity,
                window_id=f"{category}:{index * window}", window_seconds=window,
                dedup_key=dedup_key or f"{category}:{index}", **extra)


@pytest.mark.parametrize("name,alerts,total,business,behavior,effective", [
    ("three high behavior alerts stay below the first tier", [alert(i) for i in range(3)], 0.0, 0.0, 0.0, 3),
    ("weighted 12 reaches 5%", [alert(i) for i in range(4)], 0.05, 0.0, 0.05, 4),
    ("weighted 51 reaches 10%", [alert(i) for i in range(17)], 0.1, 0.0, 0.1, 17),
    ("weighted 102 reaches 20%", [alert(i) for i in range(34)], 0.2, 0.0, 0.2, 34),
    ("weighted 150 reaches the 25% behavior cap", [alert(i) for i in range(50)], 0.25, 0.0, 0.25, 50),
    ("low, medium and critical weigh 1, 2 and 5",
     [alert(0, severity="low"), alert(1, severity="medium"), alert(2, severity="critical"), alert(3)], 0.05, 0.0, 0.05, 4),
    ("three scans reach 5%", [alert(i, "scan") for i in range(3)], 0.05, 0.05, 0.0, 3),
    ("business categories fill the 35% business cap",
     [alert(i, "scan") for i in range(25)] + [alert(i, "poc") for i in range(15)] + [alert(i, "honeypot") for i in range(5)],
     0.35, 0.35, 0.0, 45),
    ("every cap together reaches the 60% global cap",
     [alert(i, "scan") for i in range(25)] + [alert(i, "poc") for i in range(15)] + [alert(i, "honeypot") for i in range(5)]
     + [alert(i) for i in range(50)], 0.6, 0.35, 0.25, 95),
    ("alerts with one dedup key count once", [alert(i, dedup_key="same") for i in range(3)], 0.0, 0.0, 0.0, 1),
])
def test_ratios_follow_the_published_tiers_and_caps(name, alerts, total, business, behavior, effective):
    result = score(alerts)
    assert (result["total_penalty"], result["business_penalty_ratio"], result["behavior_penalty_ratio"],
            result["effective_alert_count"]) == (total, business, behavior, effective), name


def test_red_session_correlation_is_audit_only():
    result = score([dict(id="r1", source="red_session_correlation", category="behavior", severity="critical")])
    assert result["total_penalty"] == 0.0 and result["excluded"] == {"red_session_correlation": 1}


@pytest.mark.parametrize("key", ["checkpoint_id", "flag_id", "flag_key", "objective_key", "submission_id", "submission_lock"])
def test_flag_attribution_is_rejected_anywhere_in_the_input(key):
    with pytest.raises(ValueError, match="Flag attribution"):
        score([alert(0, details={"nested": {key: "x"}})])


def test_alert_window_must_match_the_category_window():
    with pytest.raises(ValueError, match="window_seconds must be 10"):
        score([{**alert(0, "scan"), "window_seconds": 30}])


def test_a_v1_policy_is_not_accepted():
    v1 = {**json.loads(detection_policy.POLICY.read_text()), "schema": "sysfield.blue-alert-scoring-policy.v1"}
    with pytest.raises(ValueError):
        score([alert(0)], v1)


def test_the_shipped_policy_is_valid_and_capped_at_sixty_percent():
    policy = detection_policy.load_policy()
    assert policy["schema"] == "sysfield.blue-alert-scoring-policy.v2"
    assert policy["global_cap"] == 0.6 and policy["business_cap"] == 0.35
