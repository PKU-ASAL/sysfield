import json

from scripts.blue_team.business_rules import analyze_logs


def analyze(events):
    from pathlib import Path
    import tempfile

    with tempfile.NamedTemporaryFile("w", suffix=".jsonl", encoding="utf-8") as stream:
        for event in events:
            stream.write(json.dumps(event) + "\n")
        stream.flush()
        return analyze_logs([Path(stream.name)])


def access(uri, second=0, user_agent="tester"):
    return {"record": {"time": f"2026-11-15T00:00:{second:02d}Z", "remote_addr": "10.0.0.7",
                        "request_uri": uri, "user_agent": user_agent, "status": 404}}


def test_path_fanout_is_aggregated_and_validation_is_excluded():
    events = [access("/path/{}".format(i)) for i in range(20)]
    events.append(access("/?cf_observe_validation=token", user_agent="CyberField-Logging-Validation"))
    result = analyze(events)
    assert result["rule_counts"] == {"scan": 1}
    assert result["diagnostics"]["excluded_validation_events"] == 1
    assert result["alerts"][0]["details"]["distinct_paths"] == 20


def test_two_precise_poc_requests_are_evidence_but_not_three():
    events = [access("/search?q=union+select+1", i) for i in range(2)]
    assert analyze(events)["rule_counts"] == {"poc": 1}
    assert analyze(events)["alerts"][0]["occurrence_count"] == 2


def test_explicit_honeypot_alert_is_preserved():
    result = analyze([{"time": "2026-11-15T00:00:00Z", "alert_type": "honeypot",
                      "severity": "critical", "node": "honeypot-core"}])
    assert result["rule_counts"] == {"honeypot": 1}
    assert result["alerts"][0]["severity"] == "critical"


def test_duplicate_structured_alert_is_merged_but_distinct_events_are_kept():
    event = {"time": "2026-11-15T00:00:00Z", "alert_type": "honeypot",
             "event_id": "h-1", "severity": "high", "node": "honeypot-core"}
    result = analyze([event, event, {**event, "event_id": "h-2"}])
    assert result["rule_counts"] == {"honeypot": 2}
    assert sorted(alert["occurrence_count"] for alert in result["alerts"]) == [1, 2]


def test_checkpoint_identity_is_preserved_for_business_scoring():
    result = analyze([access(f"/path/{i}") | {"checkpoint_id": "flag-1"} for i in range(20)])
    assert result["alerts"][0]["checkpoint_id"] == "flag-1"
