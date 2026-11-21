import json

import pytest

from detection.core.rules.business_rules import POLICY, analyze_logs, load_policy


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


def collector_file(root, node, source, name, lines, generation=0, *, scenario="scenario", assignment="assign-abc"):
    path = (root / "team--t-1" / scenario / "蜜罐" / f"{assignment}-G{generation}" / "worker-01"
            / node / ("c" * 64) / f"{source}-0123456789ab" / name)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text("".join(line + "\n" for line in lines), encoding="utf-8")
    return path


def cowrie(second, src="10.204.1.163", eventid="cowrie.session.connect"):
    return json.dumps({"eventid": eventid, "src_ip": src, "session": "s1",
                       "timestamp": f"2026-11-15T00:{second // 60:02d}:{second % 60:02d}.000000Z"})


def test_native_cowrie_hits_become_one_episode_and_skip_loopback(tmp_path):
    collector_file(tmp_path, "honeypot-office", "_var_lib_honeypot_hits.jsonl", "1-2-0.jsonl", [
        cowrie(0, src="127.0.0.1"), cowrie(1), cowrie(2, eventid="cowrie.login.failed"),
        cowrie(30, eventid="cowrie.command.input"),
    ])
    result = analyze_logs([tmp_path])
    assert result["rule_counts"] == {"honeypot": 1}
    [alert] = result["alerts"]
    assert alert["occurrence_count"] == 3
    assert alert["severity"] == "critical"
    assert alert["window_seconds"] == 60
    assert alert["details"]["node"] == "honeypot-office"
    assert alert["details"]["depth_counts"] == {"auth": 1, "command": 1, "touch": 1}
    assert result["diagnostics"]["excluded_honeypot_events"] == 1


def test_idle_gap_splits_episodes_per_source(tmp_path):
    collector_file(tmp_path, "honeypot-office", "_var_lib_honeypot_hits.jsonl", "1-2-0.jsonl", [
        cowrie(0), cowrie(900), cowrie(1801), cowrie(5, src="10.204.1.11"),
    ])
    alerts = analyze_logs([tmp_path])["alerts"]
    assert sorted((a["details"]["source_ip"], a["occurrence_count"]) for a in alerts) == [
        ("10.204.1.11", 1), ("10.204.1.163", 1), ("10.204.1.163", 2)]


def test_opencanary_daemon_lines_are_dropped_and_naive_utc_time_parsed(tmp_path):
    boot = {"logtype": 1001, "src_host": "", "utc_time": "2026-11-15 00:00:00.000001",
            "logdata": {"msg": {"logdata": "Canary running!!!"}}}
    login = {"logtype": 3001, "src_host": "10.204.1.163", "utc_time": "2026-11-15 00:00:10.5",
             "logdata": {"USERNAME": "admin", "PASSWORD": "x"}}
    collector_file(tmp_path, "honeypot-dev", "_var_lib_honeypot_hits.jsonl", "1-2-0.jsonl",
                   [json.dumps(boot), json.dumps(login)])
    result = analyze_logs([tmp_path])
    [alert] = result["alerts"]
    assert alert["details"]["started_at"] == "2026-11-15T00:00:10.500000+00:00"
    assert alert["severity"] == "high"
    assert result["diagnostics"]["invalid_time_events"] == []


def test_apache_audit_log_skips_health_check(tmp_path):
    row = "2026-11-15T00:00:{s:02d}\t+0000\t{ip}\t10.204.1.234\tGET\t/user/login\t\t200\t7771\t5\t-\tcurl/8.5.0"
    collector_file(tmp_path, "blog", "_var_log_cyberfield_apache_access.log", "1-2-0.log", [
        row.format(s=0, ip="127.0.0.1"), row.format(s=1, ip="10.204.1.163"), row.format(s=2, ip="10.204.1.163"),
    ])
    [alert] = analyze_logs([tmp_path])["alerts"]
    assert alert["occurrence_count"] == 2
    assert alert["details"]["action_examples"] == ["http_request"]
    assert "/user/login" not in json.dumps(alert)


def test_mysql_general_log_counts_attacker_logins_not_app_account(tmp_path):
    collector_file(tmp_path, "blogdb", "_var_lib_mysql_cyberfield-general.log", "1-2-0.log", [
        "Time                 Id Command    Argument",
        "2026-11-15T00:00:00.000001Z\t    5 Connect\tdrupal@10.204.1.234 on drupal using SSL/TLS",
        "2026-11-15T00:00:00.000002Z\t    5 Query\tSELECT 1",
        "2026-11-15T00:00:01.000001Z\t    6 Connect\troot@10.204.1.234 on  using SSL/TLS",
        "2026-11-15T00:00:01.000002Z\t    6 Connect\tAccess denied for user 'root'@'10.204.1.234' (using password: YES)",
        "2026-11-15T00:00:02.000001Z\t    7 Connect\troot@127.0.0.1 on backup using SSL/TLS",
        "2026-11-15T00:00:02.000002Z\t    7 Query\tSELECT COUNT(*) FROM flag",
    ])
    result = analyze_logs([tmp_path])
    [alert] = result["alerts"]
    assert alert["details"]["source_ip"] == "10.204.1.234"
    assert alert["occurrence_count"] == 1
    assert result["diagnostics"]["excluded_honeypot_events"] == 4


def test_unsupported_honeypot_sources_and_non_honeypot_dirs_are_ignored(tmp_path):
    collector_file(tmp_path, "blog", "docker-json", "1-2-0.jsonl", ['{"log":"AH00558","time":"x"}'])
    waf = tmp_path / "team--t-1" / "scenario" / "WAF" / "x.jsonl"
    waf.parent.mkdir(parents=True)
    waf.write_text("not json\n")
    result = analyze_logs([tmp_path])
    assert result["event_count"] == 0 and result["alerts"] == []


def test_native_honeypot_events_carry_collector_generation(tmp_path):
    from detection.core.rules.business_rules import iter_log_events

    path = collector_file(tmp_path, "honeypot-office", "_var_lib_honeypot_hits.jsonl", "1-2-0.jsonl",
                          [cowrie(0)], generation=1)
    [(ref, _, record, _)] = list(iter_log_events([path]))
    assert record["generation"] == 1
    assert ref == "honeypot-office/_var_lib_honeypot_hits.jsonl/1-2-0.jsonl:1"


def scoped(paths, scenario="L5-manufacturing-prod"):
    return analyze_logs(paths, honeypot_scenario=scenario, honeypot_assignment="assign-abc-G0")


def test_scoped_manufacturing_sources_and_rotation(tmp_path):
    hits = "_var_lib_honeypot_hits.jsonl"
    scenario = "L3-manufacturing-prod"
    row = cowrie(0)
    original = collector_file(tmp_path, "honeypot-office", hits, "1-2-0.jsonl", [row, row], scenario=scenario)
    rotated = collector_file(tmp_path, "honeypot-office", hits + ".1", "1-3-0.jsonl", [row, row, cowrie(1)],
                             scenario=scenario)
    initial = scoped([original])["alerts"][0]
    collector_file(tmp_path, "honeypot-office", hits, "1-2-0.jsonl", [cowrie(5)], generation=1, scenario=scenario)
    collector_file(tmp_path, "honeypot-office", hits, "1-2-0.jsonl", [cowrie(6)], scenario=scenario,
                   assignment="assign-other")
    collector_file(tmp_path, "honeypot-office", hits, "1-2-0.jsonl", [cowrie(7)], scenario="L5-office-intranet")
    collector_file(tmp_path, "not-a-decoy", hits, "1-2-0.jsonl", [cowrie(8)], scenario=scenario)
    collector_file(tmp_path, "honeypot-dmz", hits, "1-2-0.jsonl", [cowrie(9), "{"], scenario=scenario)
    canary = {"logtype": 2000, "utc_time": "2026-11-15 00:00:03", "src_host": "::1"}
    collector_file(tmp_path, "honeypot-dev", hits, "1-2-0.jsonl", [json.dumps(canary)], scenario=scenario)

    result = scoped([tmp_path, original, rotated])
    [alert] = result["alerts"]
    assert alert["id"] == initial["id"]
    assert alert["occurrence_count"] == 3
    assert alert["details"]["collector_assignment"] == "assign-abc-G0"
    assert result["diagnostics"]["excluded_honeypot_events"] == 1
    diagnostics = result["diagnostics"]["honeypot_sources"]
    assert diagnostics["honeypot-office"]["files"] == 2
    assert diagnostics["honeypot-dmz"]["unparseable_records"] == 2
    assert diagnostics["honeypot-dev"]["parsed_records"] == 1
    assert diagnostics["honeypot-core"]["files"] == 0
    assert scoped([rotated, original, tmp_path])["alerts"] == result["alerts"]


def test_scoped_office_honeypots_and_structured_input(tmp_path):
    scenario = "L5-杉数科技办公内网渗透 v2"
    collector_file(tmp_path, "blog", "_var_log_cyberfield_apache_access.log", "1-2-0.log", [
        "2026-11-15T01:00:01\t+0100\t192.0.2.10\t192.0.2.1\tGET\t/private-marker\t\t200\t1\t5\t-\tfixture",
    ], scenario=scenario)
    for node, user in [("blogdb", "drupal"), ("backupdb", "fixture")]:
        collector_file(tmp_path, node, "_var_lib_mysql_cyberfield-general.log", "1-2-0.log", [
            f"2026-11-15T00:00:01.0Z\t 5 Connect\t{user}@192.0.2.10 on demo using SSL/TLS",
            "2026-11-15T00:00:02.0Z\t 5 Query\tprivate-marker",
        ], scenario=scenario)
    business = tmp_path / "structured.jsonl"
    business.write_text(json.dumps({"alert_type": "honeypot", "time": "2026-11-15T00:00:01Z"}) + "\n")
    result = scoped([tmp_path, business], "L5-office-intranet")
    assert result["rule_counts"] == {"honeypot": 3}
    assert sorted(item["occurrence_count"] for item in result["alerts"]) == [1, 1, 2]
    assert result["diagnostics"]["excluded_honeypot_events"] == 2
    assert "private-marker" not in json.dumps(result)


def test_scoped_alterhive_deduplicates_snapshot_prefix_and_shared_alert(tmp_path):
    def command(second, output):
        return {"timestamp": f"2026-11-15T00:00:{second:02d}Z", "command": "private-marker", "output": output}

    session = {"session_id": "fixture", "source_ip": "[2001:db8::10]:5000", "started_at": "2026-11-15T00:00:00Z"}
    for number, commands in enumerate(([command(1, "first")], [command(1, "updated"), command(2, "second")])):
        snapshot = {"index": {"session_id": "fixture", "command_count": len(commands)},
                    "session": {"ok": True, "data": {**session, "commands": commands}}, "commands": commands}
        collector_file(tmp_path, "ah-prod", "alterhive", f"fixture-{number:064x}.jsonl", [json.dumps(snapshot)],
                       scenario="backup-L5-port-customs")
    [alert] = scoped([tmp_path], "L5-port-customs")["alerts"]
    assert alert["details"]["source_ip"] == "2001:db8::10"
    assert alert["details"]["depth_counts"] == {"auth": 1, "command": 2}
    assert "private-marker" not in json.dumps(alert)

    native = json.loads(cowrie(0)) | {"event_id": "shared"}
    collector_file(tmp_path, "honeypot-office", "_var_lib_honeypot_hits.jsonl", "1-2-0.jsonl", [json.dumps(native)],
                   scenario="L5-manufacturing-prod")
    explicit = tmp_path / "explicit.jsonl"
    explicit.write_text(json.dumps({"alert_type": "honeypot", "event_id": "shared", "time": native["timestamp"]}) + "\n")
    [alert] = scoped([tmp_path, explicit])["alerts"]
    assert alert["details"]["explicit"] is True


def test_alterhive_forensic_detail_and_bad_snapshot(tmp_path):
    scenario = "L5-port-customs"
    detail = {"ok": True, "data": {"session_id": "fixture", "remote_addr": "192.0.2.1:12345",
                                   "commands": [{"timestamp": "2026-11-15T00:00:02Z",
                                                 "command": "private-marker", "output": "private-marker"}]}}
    collector_file(tmp_path, "ah-prod", "alterhive", "detail.json", [json.dumps(detail, indent=2)], scenario=scenario)
    collector_file(tmp_path, "ah-prod", "alterhive", "malformed.jsonl", [json.dumps({
        "index": {"session_id": "other"}, "session": detail, "commands": {},
    })], scenario=scenario)
    result = scoped([tmp_path], scenario)
    [alert] = result["alerts"]
    assert alert["details"]["depth_counts"] == {"command": 1}
    assert alert["details"]["source_ip"] == "192.0.2.1"
    assert result["diagnostics"]["honeypot_sources"]["ah-prod"]["unparseable_records"] == 1
    assert "private-marker" not in json.dumps(result)


def test_scope_ignores_symlink_and_keeps_distinct_episodes_in_one_bucket(tmp_path):
    hits = "_var_lib_honeypot_hits.jsonl"
    scenario = "L5-manufacturing-prod"
    path = collector_file(tmp_path, "honeypot-office", hits, "1-2-0.jsonl", [cowrie(0), cowrie(2)], scenario=scenario)
    (path.parent / "linked.jsonl").symlink_to(path)
    policy = load_policy()
    policy["honeypot"]["episode_idle_seconds"] = 1
    result = analyze_logs([path.parents[5]], policy, honeypot_scenario=scenario, honeypot_assignment="assign-abc-G0")
    assert result["diagnostics"]["honeypot_sources"]["honeypot-office"]["files"] == 1
    assert len({alert["id"] for alert in result["alerts"]}) == 2
    assert len({alert["window_id"] for alert in result["alerts"]}) == 1


def test_scope_requires_supported_scenario_and_exact_generation(tmp_path):
    for scenario, assignment in [("L5-manufacturing-prod", "assign-abc"), ("other", "assign-abc-G0"),
                                 (None, "assign-abc-G0"), ("L5-manufacturing-prod", None)]:
        with pytest.raises(ValueError):
            analyze_logs([tmp_path], honeypot_scenario=scenario, honeypot_assignment=assignment)


def test_business_poc_matches_request_fields_only():
    normal = access("/health")
    normal["record"]["server_note"] = "${APP_HOME}"
    host = {"time": normal["record"]["time"], "process_exec": {"process": {"arguments": "${APP_HOME}"}}}
    assert analyze([normal, host])["alerts"] == []
    assert analyze([access("/example", user_agent="${request}")])["rule_counts"] == {"poc": 1}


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
