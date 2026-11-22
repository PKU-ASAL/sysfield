"""Business alerts are scoped to the environment: a flag label on an event never splits or labels them."""
from datetime import datetime, timezone

import pytest

from detection.core.rules.business_rules import analyze_log_events

AT = datetime(2026, 11, 21, 0, 0, 1, tzinfo=timezone.utc)


def analyze(events):
    return analyze_log_events(iter(events))


def access(index, **extra):
    record = {"node": "portal", "uri": f"/path-{index}", **extra}
    return (f"e{index}", {"event_id": f"e{index}", "record": record}, record, AT)


def shape(alert):
    return {key: alert[key] for key in ("category", "severity", "window_id", "occurrence_count", "evidence_count")}


def test_scan_counts_paths_across_flag_labels_in_one_alert():
    result = analyze([access(i, checkpoint_id=f"flag-{i % 2}") for i in range(20)])
    [alert] = result["alerts"]
    assert shape(alert) == {"category": "scan", "severity": "medium", "window_id": f"scan:{int(AT.timestamp()) // 10 * 10}",
                            "occurrence_count": 20, "evidence_count": 20}
    assert alert["details"]["distinct_paths"] == 20


def test_below_the_path_threshold_there_is_no_alert_whatever_the_labels():
    assert analyze([access(i, checkpoint_id=f"flag-{i % 2}") for i in range(19)])["alerts"] == []


def test_poc_patterns_group_by_source_not_by_flag():
    events = [access(i, checkpoint_id=f"flag-{i % 2}", request_uri=f"/x?id=1 union select {i}") for i in range(3)]
    [alert] = analyze(events)["alerts"]
    assert (alert["category"], alert["occurrence_count"]) == ("poc", 3)


def test_explicit_alerts_with_the_same_identity_merge_even_when_labelled_for_different_flags():
    def explicit(flag):
        record = {"alert_type": "honeypot", "event_id": "same-id", "checkpoint_id": flag}
        return ("ref-" + flag, {"event_id": "same-id", "record": record}, record, AT)
    [alert] = analyze([explicit("flag-0"), explicit("flag-1")])["alerts"]
    assert (alert["category"], alert["occurrence_count"], alert["evidence_refs"]) == (
        "honeypot", 2, ["ref-flag-0", "ref-flag-1"])


def test_one_native_honeypot_episode_per_attacker_regardless_of_flag_labels():
    def hit(index, flag):
        native = {"node": "honeypot-a", "source_ip": "203.0.113.9", "depth": "request", "kind": "http",
                  "event_id": f"h{index}"}
        record = {"honeypot": native, "checkpoint_id": flag}
        return (f"h{index}", {"event_id": f"h{index}", "record": record}, record, AT)
    result = analyze([hit(0, "flag-0"), hit(1, "flag-1"), hit(2, "flag-0")])
    [alert] = result["alerts"]
    assert (alert["category"], alert["occurrence_count"], alert["details"]["depth_counts"]) == (
        "honeypot", 3, {"request": 3})


@pytest.mark.parametrize("label", ["checkpoint_id", "flag_id", "flag_key", "objective_key"])
def test_no_alert_ever_carries_a_flag_attribution_field(label):
    events = [access(i, **{label: "flag-1"}) for i in range(20)]
    for alert in analyze(events)["alerts"]:
        assert "checkpoint_id" not in alert
        assert not {"checkpoint_id", "flag_id", "flag_key", "objective_key"} & set(alert["details"])
