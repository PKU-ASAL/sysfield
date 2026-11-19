import copy

from scripts.blue_team.alert_scoring import load_policy, score_alerts


def alert(index, source="business", category="scan", severity="medium", dedup_key=None):
    row = {"id": f"a-{index}", "source": source, "category": category, "severity": severity,
           "window_id": f"{category}:window-{index}",
           "window_seconds": {"scan": 10, "poc": 30, "honeypot": 60, "behavior": 30}[category],
           "dedup_key": dedup_key or f"{source}:{category}:window-{index}"}
    return row


def test_scan_thresholds_follow_teacher_policy():
    policy = load_policy()
    for count, expected in ((100, 0.0), (101, 0.05), (301, 0.07), (501, 0.10)):
        result = score_alerts([alert(i) for i in range(count)], policy)
        row = next(item for item in result["penalties"] if item["category"] == "scan")
        assert row["penalty"] == expected


def test_alerts_are_deduplicated_and_occurrences_remain_evidence():
    rows = [alert(1, dedup_key="same-window"), alert(2, dedup_key="same-window")]
    result = score_alerts(rows)
    assert result["raw_alert_count"] == 2
    assert result["effective_alert_count"] == 1
    assert result["counts"]["business.scan"] == 1
    assert result["duplicate_alert_ids"] == ["a-2"]
    assert result["effective_alerts"][0]["occurrence_count"] == 2


def test_behavior_uses_severity_weights_and_has_thirty_percent_cap():
    rows = [alert(i, "telemetry", "behavior", "critical") for i in range(20)]
    result = score_alerts(rows)
    row = next(item for item in result["penalties"] if item["category"] == "behavior")
    assert row["effective_count"] == 100
    assert row["penalty"] == 0.3


def test_poc_allows_two_precise_attempts_before_first_penalty():
    policy = load_policy()
    assert score_alerts([alert(i, category="poc") for i in range(2)], policy)["total_penalty"] == 0
    assert score_alerts([alert(i, category="poc") for i in range(3)], policy)["total_penalty"] == 0.03


def test_red_session_correlation_is_audit_only():
    rows = [alert(1, "red_session_correlation", "behavior", "critical")]
    result = score_alerts(rows)
    assert result["total_penalty"] == 0
    assert result["excluded"]["red_session_correlation"] == 1


def test_multiple_categories_add_but_global_cap_applies():
    rows = ([alert(i, category="scan") for i in range(501)]
            + [alert(1000 + i, category="honeypot") for i in range(5)]
            + [alert(2000 + i, "telemetry", "behavior", "critical") for i in range(20)])
    result = score_alerts(rows)
    assert result["total_penalty"] == 0.6
    assert result["remaining_score_ratio"] == 0.4


def test_input_objects_are_not_mutated():
    rows = [alert(1, dedup_key="same")]
    original = copy.deepcopy(rows)
    score_alerts(rows)
    assert rows == original
