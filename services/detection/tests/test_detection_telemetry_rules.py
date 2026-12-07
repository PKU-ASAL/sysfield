import json

import pytest

from detection.adapter.sqlite import Store
from detection.core.rules.telemetry_rules import analyze_events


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


@pytest.mark.parametrize(("binary", "arguments"), [
    ("/synthetic/bin/nmap", ""),
    ("/bin/sh", "-c 'masscan'"),
    ("/bin/sh", '-c "/synthetic/bin/zmap"'),
])
def test_scanner_name_in_quoted_token_or_executable_path(binary, arguments):
    event = {"time": "2026-11-15T00:00:00Z", "process_exec": {
        "process": process(binary, arguments),
    }}
    assert analyze_events_from_events([event])["rule_counts"] == {"network_scan": 1}


@pytest.mark.parametrize("arguments", [
    "/synthetic/logs/nmap.log",
    "'socat-notes.txt'",
    '"--ncat"',
    "masscan_helper",
])
def test_scanner_name_near_matches_are_not_alerted(arguments):
    event = {"time": "2026-11-15T00:00:00Z", "process_exec": {
        "process": process("/synthetic/bin/fixture-reader", arguments),
    }}
    assert analyze_events_from_events([event])["alerts"] == []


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


def analyze_events_from_events(events):
    from pathlib import Path
    import tempfile

    with tempfile.NamedTemporaryFile("w", suffix=".jsonl", encoding="utf-8") as stream:
        for event in events:
            stream.write(json.dumps(event) + "\n")
        stream.flush()
        return analyze_events([Path(stream.name)])


@pytest.mark.parametrize("path", ["/opt/sysfield/web-flag", "/opt/cyberfield/web-flag", "/opt/sysfield/flag"])
def test_expected_flag_read_is_recognized_on_every_scenario_flag_path(path):
    """Scenarios moved their flag from /opt/cyberfield to /opt/sysfield; a legitimate read must not score."""
    for binary, arguments in (("/bin/cat", path), ("/bin/bash", f"-c cat {path}"), ("/usr/bin/head", f"-c 64 {path}")):
        events = [{"time": "2026-11-15T00:00:00Z", "process_exec": {"process": process(binary, arguments)}}]
        assert analyze_events_from_events(events)["alerts"] == [], (binary, arguments)


@pytest.mark.parametrize("arguments", [
    "-c 'cat /opt/sysfield/web-flag | base64 | sh'",
    "-c 'cat /opt/sysfield/web-flag; cat /etc/shadow'",
    "-c 'cat /opt/sysfield/web-flag > /tmp/out'",
])
def test_flag_read_that_chains_or_exfiltrates_is_still_judged(arguments):
    events = [{"time": "2026-11-15T00:00:00Z", "process_exec": {"process": process("/bin/sh", arguments)}}]
    assert analyze_events_from_events(events)["alerts"] != []


JENKINS_START = '/bin/sh -c "echo "$JENKINS_FLAG" > /var/jenkins_home/flag && chmod 644 /var/jenkins_home/flag"'


def _exec(command, exec_id):
    binary, _, arguments = command.partition(" ")
    return {"time": "2026-11-15T00:00:00Z", "process_exec": {"process": {
        "binary": binary, "arguments": arguments, "docker": "container-a", "exec_id": exec_id}}}


def test_scenario_startup_flag_provisioning_is_not_sensitive_access():
    events = [_exec(JENKINS_START, "start"), _exec("/bin/chmod 644 /var/jenkins_home/flag", "chmod")]
    assert analyze_events_from_events(events)["alerts"] == []


@pytest.mark.parametrize("command", [
    JENKINS_START + " && cat /etc/shadow",                       # a payload appended to the startup command
    '/bin/sh -c "echo "$JENKINS_FLAG" > /tmp/x && chmod 644 /var/jenkins_home/flag"',  # different target
    "/bin/chmod 777 /var/jenkins_home/flag",                      # different mode
])
def test_only_the_exact_startup_commands_are_exempt(command):
    assert analyze_events_from_events([_exec(command, "x")])["rule_counts"] == {"sensitive_access": 1}


@pytest.mark.parametrize(("kind", "process_fields", "parent_fields", "expected"), [
    ("process_exec", {}, {}, {}),
    ("process_exec", {}, None, {"sensitive_access": 1}),
    ("process_exec", {"uid": 1000}, {}, {"sensitive_access": 1}),
    ("process_exec", {}, {"uid": 1000}, {"sensitive_access": 1}),
    ("process_exec", {}, {"docker": "container-b"}, {"sensitive_access": 1}),
    ("process_exec", {}, {"exec_id": "different"}, {"sensitive_access": 1}),
    ("process_exec", {}, {"arguments": "/opt/sysfield/flaglization.sh extra"}, {"sensitive_access": 1}),
    ("process_exec", {"sysfield_node": "other"}, {}, {"sensitive_access": 1}),
    ("process_exec", {"arguments": "0777 /flag"}, {}, {"sensitive_access": 1}),
    ("process_exec", {"arguments": "0444 /flag /etc/passwd"}, {}, {"sensitive_access": 1}),
    ("process_kprobe", {}, {}, {"sensitive_access": 1}),
])
def test_portal_flag_initialization_requires_matching_exec_evidence(tmp_path, kind, process_fields,
                                                                  parent_fields, expected):
    event = _exec("/bin/chmod 0444 /flag", "chmod")
    event["event_id"] = "flag-permissions"
    payload = event[kind] = event.pop("process_exec")
    payload["process"].update({"uid": 0, "parent_exec_id": "init", "sysfield_node": "portal"} | process_fields)
    if parent_fields is not None:
        payload["parent"] = ({"binary": "/bin/sh", "arguments": "/opt/sysfield/flaglization.sh",
                             "uid": 0, "docker": "container-a", "exec_id": "init"} | parent_fields)

    assert analyze_events_from_events([event])["rule_counts"] == expected

    store = Store(tmp_path / "state.db", "test-cursor-secret-32-characters!!")
    try:
        scope = {"campaign_id": "test", "assignment_id": "portal", "generation": 0}
        store.consume(scope, [event], "end")
        alerts = store.query(scope)["alerts"]
        assert [alert["rule_id"] for alert in alerts] == list(expected)
    finally:
        store.close()
