import json

from scripts.blue_team.business_rules import POLICY, analyze_logs, load_policy


def analyze(events, policy=None):
    from pathlib import Path
    import tempfile

    with tempfile.NamedTemporaryFile("w", suffix=".jsonl", encoding="utf-8") as stream:
        for event in events:
            stream.write(json.dumps(event) + "\n")
        stream.flush()
        return analyze_logs([Path(stream.name)], policy)


def access(uri, second=0, user_agent="tester"):
    return {"record": {"time": f"2026-11-15T00:00:{second:02d}Z", "remote_addr": "10.0.0.7",
                        "request_uri": uri, "user_agent": user_agent, "status": 404}}


def test_path_fanout_is_aggregated():
    result = analyze([access(f"/path/{i}") for i in range(20)])
    assert result["rule_counts"] == {"scan": 1}
    assert result["diagnostics"]["excluded_validation_events"] == 0
    assert result["alerts"][0]["details"]["distinct_paths"] == 20


def test_legacy_validation_exclusions_do_not_drop_access_records(tmp_path):
    policy = json.loads(POLICY.read_text())
    policy["validation_exclusions"] = ["synthetic fixture label"]
    legacy_policy = tmp_path / "legacy-policy.json"
    legacy_policy.write_text(json.dumps(policy))
    events = [access(f"/sample/{i}", user_agent="synthetic fixture label") for i in range(20)]

    result = analyze(events, load_policy(legacy_policy))

    assert result["rule_counts"] == {"scan": 1}
    assert result["diagnostics"]["excluded_validation_events"] == 0
    assert result["alerts"][0]["evidence_count"] == 20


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


def test_exported_honeypot_groups_interactions_and_filters_noise():
    def interaction(minute, second, ip, user="visitor"):
        return {"time": f"2026-11-15T00:{minute:02d}:{second:02d}Z",
                "honeypot": {"node": "blogdb", "source_ip": ip, "user": user}}

    first_hit = {**interaction(0, 0, "192.0.2.10"), "event_id": "hit-1"}
    result = analyze([
        interaction(0, 0, "127.0.0.1"),
        interaction(0, 0, "192.0.2.10", "drupal"),
        first_hit,
        first_hit,
        interaction(15, 0, "192.0.2.10"),
        interaction(30, 1, "192.0.2.10"),
    ])
    assert sorted(a["occurrence_count"] for a in result["alerts"]) == [1, 2]
    assert result["diagnostics"]["excluded_honeypot_events"] == 2
