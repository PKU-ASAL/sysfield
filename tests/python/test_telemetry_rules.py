import json

from scripts.blue_team.telemetry_rules import analyze_events


def process(binary, arguments, docker="container-a"):
    return {"binary": binary, "arguments": arguments, "docker": docker,
            "exec_id": binary + arguments, "pid": 10}


def tcp_event(index, destination_port, destination_ip="10.0.0.2"):
    return {"time": "2026-11-15T00:00:00Z", "process_kprobe": {
        "function_name": "tcp_connect", "process": process("/bin/bash", "-c scan"),
        "args": [{"sock_arg": {"daddr": destination_ip, "dport": destination_port,
                                 "saddr": "10.0.0.1", "sport": 30000 + index}}]}}


def test_network_fanout_is_one_compact_alert_per_window():
    events = [tcp_event(i, 1000 + i) for i in range(20)]
    result = analyze_events_from_events(events)
    assert result["rule_counts"] == {"network_fanout": 1}
    alert = result["alerts"][0]
    assert alert["severity"] == "medium"
    assert alert["occurrence_count"] == 20
    assert alert["window_seconds"] == 30
    assert alert["details"]["detection_window_seconds"] == 10


def test_normal_health_and_flaglization_commands_are_suppressed():
    events = [
        {"time": "2026-11-15T00:00:00Z", "process_exec": {"process": process("/usr/bin/curl", "-fsS http://127.0.0.1:8080/")}},
        {"time": "2026-11-15T00:00:01Z", "process_exec": {"process": process("/bin/sh", "/opt/cyberfield/flaglization.sh")}},
    ]
    result = analyze_events_from_events(events)
    assert result["alerts"] == []


def test_expected_flag_read_is_not_sensitive_access_but_chained_staging_is():
    normal = [{"time": "2026-11-15T00:00:00Z", "process_exec": {"process": process(
        "/bin/cat", "/flag1"
    )}}]
    assert analyze_events_from_events(normal)["alerts"] == []
    chained = [{"time": "2026-11-15T00:00:00Z", "process_exec": {"process": process(
        "/bin/sh", "-c 'cat /flag1 | base64 | sh'"
    )}}]
    result = analyze_events_from_events(chained)
    assert result["rule_counts"] == {"encoded_staging": 1}


def test_allowlist_does_not_hide_high_signal_suffix():
    events = [{"time": "2026-11-15T00:00:00Z", "process_exec": {"process": process(
        "/bin/sh", "-c 'curl -fsS http://127.0.0.1:8080/; cat /root/.ssh/id_rsa'"
    )}}]
    result = analyze_events_from_events(events)
    assert result["rule_counts"] == {"sensitive_access": 1}


def test_sensitive_command_is_grouped_by_rule_and_window():
    events = [
        {"time": "2026-11-15T00:00:00Z", "process_exec": {"process": process("/bin/cat", "/root/.ssh/id_rsa")}},
        {"time": "2026-11-15T00:00:01Z", "process_exec": {"process": process("/bin/cat", "/root/.ssh/known_hosts")}},
    ]
    result = analyze_events_from_events(events)
    assert result["rule_counts"] == {"sensitive_access": 1}
    assert result["alerts"][0]["occurrence_count"] == 2


def test_same_exec_seen_in_multiple_hooks_counts_once():
    command = process("/bin/cat", "/etc/shadow")
    events = [
        {"time": "2026-11-15T00:00:00Z", "process_exec": {"process": command}},
        {"time": "2026-11-15T00:00:01Z", "process_kprobe": {"process": command}},
    ]
    result = analyze_events_from_events(events)
    assert result["alerts"][0]["occurrence_count"] == 1


def test_quoted_network_scan_and_authorized_keys_are_detected():
    events = [
        {"time": "2026-11-15T00:00:00Z", "process_exec": {"process": process(
            "/bin/sh", '-c "nmap -p 1-100 10.0.0.1"'
        )}},
        {"time": "2026-11-15T00:00:01Z", "process_exec": {"process": process(
            "/bin/sh", "-c 'mkdir -p /root/.ssh; printf x >> /root/.ssh/authorized_keys'"
        )}},
    ]
    result = analyze_events_from_events(events)
    assert result["rule_counts"] == {
        "network_scan": 1,
        "persistence": 1,
        "sensitive_access": 1,
    }


def test_scan_names_inside_paths_and_flags_are_not_network_scan():
    events = [
        {"time": "2026-11-15T00:00:00Z", "process_exec": {"process": process(
            "/usr/bin/cat", "nmap.log"
        )}},
        {"time": "2026-11-15T00:00:01Z", "process_exec": {"process": process(
            "/usr/bin/tail", "-f socat-notes.txt"
        )}},
        {"time": "2026-11-15T00:00:02Z", "process_exec": {"process": process(
            "/usr/bin/grep", "-- --nmap hosts"
        )}},
    ]
    result = analyze_events_from_events(events)
    assert result["alerts"] == []


def test_dev_tcp_and_authorized_keys_leaf_commands_are_detected():
    events = [
        {"time": "2026-11-15T00:00:00Z", "process_exec": {"process": process(
            "/bin/bash", '-c "exec 3<>/dev/tcp/127.0.0.1/9"'
        )}},
        {"time": "2026-11-15T00:00:01Z", "process_exec": {"process": process(
            "/bin/cat", "/root/.ssh/authorized_keys"
        )}},
    ]
    result = analyze_events_from_events(events)
    assert result["rule_counts"] == {
        "network_scan": 1,
        "persistence": 1,
        "sensitive_access": 1,
    }


def analyze_events_from_events(events):
    from pathlib import Path
    import tempfile

    with tempfile.NamedTemporaryFile("w", suffix=".jsonl", encoding="utf-8") as stream:
        for event in events:
            stream.write(json.dumps(event) + "\n")
        stream.flush()
        return analyze_events([Path(stream.name)])
