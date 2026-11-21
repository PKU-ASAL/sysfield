"""What a detection run keeps so alerts can be compared with trajectories after the stack is gone."""
import json

from tests.e2e.support.detection import project_event, save_run_record

FLAG = "a" * 64


def exec_frame(binary, arguments, number=1):
    return {"type": "event", "event_id": str(number), "sequence": 1, "offset": number, "event": {
        "time": "2026-11-21T00:00:01Z",
        "process_exec": {"process": {"binary": binary, "arguments": arguments, "docker": "c1",
                                     "exec_id": f"x{number}", "pid": 7, "pod": {"name": "ignored"}}}}}


def tcp_frame(port, number=2):
    return {"type": "event", "event_id": str(number), "sequence": 1, "offset": number, "event": {
        "time": "2026-11-21T00:00:02Z",
        "process_kprobe": {"function_name": "tcp_connect",
                           "process": {"binary": "/usr/bin/python", "arguments": "x", "docker": "c1", "exec_id": "t"},
                           "args": [{"sock_arg": {"daddr": "10.0.0.2", "dport": port, "saddr": "10.0.0.1", "sport": 40000}}]}}}


def test_exec_event_keeps_only_what_the_rules_read():
    kept = project_event(exec_frame("/bin/bash", "-c cat /etc/passwd")["event"])
    assert kept == {"time": "2026-11-21T00:00:01Z", "kind": "process_exec", "binary": "/bin/bash",
                    "arguments": "-c cat /etc/passwd", "docker": "c1", "exec_id": "x1"}


def test_tcp_connect_keeps_destination_and_other_hooks_are_dropped():
    kept = project_event(tcp_frame(8084)["event"])
    assert kept["kind"] == "tcp_connect" and (kept["daddr"], kept["dport"]) == ("10.0.0.2", 8084)
    assert project_event({"time": "t", "process_kprobe": {"function_name": "security_file_open", "process": {}}}) is None
    assert project_event({"time": "t", "process_exit": {"process": {}}}) is None


def test_record_is_sanitized_and_summarized(tmp_path):
    frames = {("assign-a", 0): [exec_frame("/bin/sh", f"-c echo {FLAG}"), tcp_frame(80),
                                {"type": "event", "event_id": "9", "event": {"time": "t", "process_exit": {}}}]}
    alerts = {("assign-a", 0): [{"id": "ta-1", "rule_id": "sensitive_access", "details": {"examples": [f"cat {FLAG}"]}}]}
    save_run_record(tmp_path, frames, alerts, [{"assignment_id": "assign-a", "team_id": "t-1", "generation": 0}])
    text = "".join(path.read_text() for path in tmp_path.rglob("*") if path.is_file())
    assert FLAG not in text and "[flag]" in text
    record = json.loads((tmp_path / "environments" / "assign-a-g0.json").read_text())
    assert record["event_kinds"] == {"process_exec": 1, "process_kprobe": 1, "process_exit": 1}
    assert [event["kind"] for event in record["events"]] == ["process_exec", "tcp_connect"]
    assert json.loads((tmp_path / "alerts.json").read_text())["assign-a/g0"][0]["id"] == "ta-1"
    assert json.loads((tmp_path / "index.json").read_text())[0]["team_id"] == "t-1"
