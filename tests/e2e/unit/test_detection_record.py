"""What a detection run keeps so alerts can be compared with trajectories after the stack is gone."""
import json

from tests.e2e.support.detection import (project_event, sample_host_pressure, save_environment_record,
                                         save_run_record, save_run_summary)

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


def test_per_generation_records_equal_the_all_at_once_record(tmp_path):
    frames = {("assign-a", 0): [exec_frame("/bin/sh", f"-c echo {FLAG}"), tcp_frame(80)],
              ("assign-a", 1): [tcp_frame(81)]}
    alerts = {("assign-a", 0): [{"id": "ta-1"}]}
    index = [{"assignment_id": "assign-a", "team_id": "t-1", "generation": 0}]
    whole, streamed = tmp_path / "whole", tmp_path / "streamed"
    save_run_record(whole, frames, alerts, index)
    for (assignment, generation), environment in frames.items():
        save_environment_record(streamed, assignment, generation, environment)
    save_run_summary(streamed, alerts, index)
    assert {path.relative_to(whole): path.read_text() for path in whole.rglob("*") if path.is_file()} == \
           {path.relative_to(streamed): path.read_text() for path in streamed.rglob("*") if path.is_file()}


def test_host_pressure_is_sampled_while_the_run_is_in_progress(tmp_path):
    proc = tmp_path / "proc"
    (proc / "pressure").mkdir(parents=True)
    (proc / "meminfo").write_text("MemTotal: 1 kB\nMemAvailable: 2048 kB\nSwapTotal: 4096 kB\nSwapFree: 8 kB\n")
    (proc / "loadavg").write_text("1.00 2.00 3.00 1/2 3\n")
    (proc / "pressure" / "memory").write_text("some avg10=1.00 avg60=2.00 avg300=3.00 total=4\n")
    log = tmp_path / "host-pressure.log"
    with sample_host_pressure(log, interval=0.05, proc=str(proc)):
        for _ in range(100):
            if log.exists() and log.read_text().count("\n") >= 2:
                break
            __import__("time").sleep(0.05)
    lines = [json.loads(line) for line in log.read_text().splitlines()]
    assert len(lines) >= 2
    assert lines[0]["meminfo"] == {"MemAvailable": "2048 kB", "SwapTotal": "4096 kB", "SwapFree": "8 kB"}
    assert lines[0]["loadavg"].startswith("1.00") and "avg300=3.00" in lines[0]["memory_pressure"]
    assert lines[0]["io_pressure"] == "unavailable"
    assert lines[0]["test_process_rss"] == "unavailable"  # the fake proc has no self/status
    real = tmp_path / "real.log"
    with sample_host_pressure(real, interval=0.05):
        for _ in range(100):
            if real.exists() and real.read_text().count("\n") >= 1:
                break
            __import__("time").sleep(0.05)
    assert json.loads(real.read_text().splitlines()[0])["test_process_rss"].endswith("kB")


def test_a_one_shot_stream_is_recorded_like_a_list_and_raw_frames_are_not_kept(tmp_path):
    frames = [exec_frame("/bin/sh", f"-c echo {FLAG}"), tcp_frame(80), tcp_frame(81),
              {"type": "event", "event_id": "9", "event": {"time": "t", "process_exit": {}}}]
    listed, streamed = tmp_path / "listed", tmp_path / "streamed"
    save_environment_record(listed, "assign-a", 0, frames)
    consumed = []

    def one_shot():
        for frame in frames:
            consumed.append(frame)
            yield frame
    save_environment_record(streamed, "assign-a", 0, one_shot())
    assert (listed / "environments" / "assign-a-g0.json").read_text() == (streamed / "environments" / "assign-a-g0.json").read_text()
    assert len(consumed) == len(frames)
