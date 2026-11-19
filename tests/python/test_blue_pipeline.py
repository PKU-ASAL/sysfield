import json
from datetime import datetime, timezone
from pathlib import Path

from scripts.blue_team.business_rules import analyze_logs
from scripts.blue_team.export_client import ExportCache
from scripts.blue_team.penalty_contract import PenaltyStore
from scripts.blue_team.penalty_worker import main, run_once
from scripts.blue_team.telemetry_rules import analyze_events


class FakeExportTransport:
    def __init__(self, frames):
        self.frames = frames
        self.calls = []

    def get(self, url, cursor=None):
        self.calls.append((url, cursor))
        return self.frames


def test_export_snapshot_drains_all_pages_before_settlement(tmp_path):
    class PaginatedTransport:
        def get(self, url, cursor=None):
            if cursor is None:
                return [{"type": "event", "event_id": "first", "event": {}},
                        {"type": "checkpoint", "complete": False, "next_cursor": "second-page"}]
            assert cursor == "second-page"
            return [{"type": "event", "event_id": "second", "event": {}},
                    {"type": "checkpoint", "complete": True}]

    cache = ExportCache(tmp_path / "state.json", tmp_path / "events", transport=PaginatedTransport())
    [output] = cache.pull_complete(["https://example.test/observations/export"])
    assert [json.loads(line)["event_id"] for line in output.read_text().splitlines()] == ["first", "second"]


def test_export_for_settlement_starts_fresh_after_saved_continuation(tmp_path):
    url = "https://example.test/observations/export"
    transport = FakeExportTransport([
        {"type": "event", "event_id": "existing", "event": {}},
        {"type": "checkpoint", "complete": False, "next_cursor": "old-page"},
    ])
    cache = ExportCache(tmp_path / "state.json", tmp_path / "events", transport=transport)
    cache.pull_once([url])
    transport.frames = [
        {"type": "event", "event_id": "existing", "event": {}},
        {"type": "event", "event_id": "late", "event": {}},
        {"type": "checkpoint", "complete": True},
    ]
    [output] = cache.pull_complete([url])
    assert transport.calls == [(url, None), (url, None)]
    assert [json.loads(line)["event_id"] for line in output.read_text().splitlines()] == ["existing", "late"]


def test_gateway_export_frame_is_unwrapped_for_both_detectors(tmp_path):
    business = {
        "type": "event",
        "event_id": "business-1",
        "sequence": 1,
        "offset": 0,
        "event": {"record": {"time": "2026-11-15T00:00:00Z", "request_uri": "/x", "remote_addr": "10.0.0.1"}, "checkpoint_id": "flag-1"},
    }
    telemetry = {
        "type": "event",
        "event_id": "telemetry-1",
        "sequence": 1,
        "offset": 1,
        "event": {"time": "2026-11-15T00:00:00Z", "process_exec": {"process": {"binary": "/bin/cat", "arguments": "/etc/shadow", "docker": "c1", "exec_id": "e1"}}},
    }
    path = tmp_path / "export.jsonl"
    path.write_text(json.dumps(business) + "\n" + json.dumps(telemetry) + "\n" + json.dumps({"type": "checkpoint", "complete": True}) + "\n")
    b = analyze_logs([path])
    assert b["event_count"] == 3
    assert b["alerts"] == []
    t = analyze_events([path])
    assert t["rule_counts"] == {"sensitive_access": 1}


def test_export_cache_replays_complete_snapshot_without_duplicates(tmp_path):
    timestamp = "2026-11-15T00:00:00Z"
    frames = [
        {"type": "event", "event_id": "decoy-visit", "event": {
            "record": {"time": timestamp, "request_uri": "/demo/decoy", "alert_type": "honeypot"},
            "checkpoint_id": "demo-decoy",
        }},
        {"type": "event", "event_id": "status-check", "event": {
            "time": timestamp,
            "process_exec": {"process": {
                "binary": "/usr/bin/echo", "arguments": "service ready", "docker": "demo", "exec_id": "status-1",
            }},
        }},
        {"type": "checkpoint", "complete": True},
    ]
    transport = FakeExportTransport(frames)
    cache = ExportCache(tmp_path / "state.json", tmp_path / "events", transport=transport)
    store = PenaltyStore(tmp_path / "ledger.json")
    url = "https://example.test/v1/assignments/a/observations/export"
    paths = cache.pull_once([url])
    options = dict(business_logs=paths, telemetry_events=paths, checkpoint_scores={"demo-decoy": 300})

    run_once(store, "campaign", "team", **options)
    ledger = store.export()
    assert set(ledger["checkpoints"]) == {"demo-decoy"}
    checkpoint = ledger["checkpoints"]["demo-decoy"]
    assert checkpoint["adjusted_score"] == 270
    assert ledger["competition"]["alerts"] == []
    assert ledger["competition"]["penalty_ratio"] == 0

    assert cache.pull_once([url]) == paths
    [output] = paths
    assert [json.loads(line)["event_id"] for line in output.read_text().splitlines()] == ["decoy-visit", "status-check"]
    assert len(transport.calls) == 2
    replay, = run_once(store, "campaign", "team", **options)
    assert not replay["changed"]
    assert replay["version"] == ledger["version"]


def test_worker_keeps_multiple_checkpoint_flags_separate(tmp_path):
    log = tmp_path / "business.jsonl"
    events = []
    for i in range(20):
        events.append({"record": {"time": "2026-11-15T00:00:00Z", "remote_addr": "10.0.0.1", "request_uri": f"/a/{i}"}, "checkpoint_id": "flag-a"})
    for i in range(20):
        events.append({"record": {"time": "2026-11-15T00:00:00Z", "remote_addr": "10.0.0.2", "request_uri": f"/b/{i}"}, "checkpoint_id": "flag-b"})
    log.write_text("\n".join(json.dumps(row) for row in events) + "\n")
    store = PenaltyStore(tmp_path / "ledger.json")
    run_once(store, "campaign", "team", business_logs=[log], checkpoint_scores={"flag-a": 100, "flag-b": 200})
    ledger = store.export()
    assert set(ledger["checkpoints"]) == {"flag-a", "flag-b"}
    assert ledger["checkpoints"]["flag-a"]["base_score"] == 100
    assert ledger["checkpoints"]["flag-b"]["base_score"] == 200


def test_worker_quarantines_business_alert_without_flag_identity(tmp_path):
    log = tmp_path / "business.jsonl"
    rows = [{"time": "2026-11-15T00:00:00Z", "alert_type": "honeypot", "event_id": "hp-1"}]
    log.write_text("\n".join(json.dumps(row) for row in rows) + "\n")
    store = PenaltyStore(tmp_path / "ledger.json")
    quarantine = tmp_path / "unattributed.jsonl"
    run_once(store, "campaign", "team", business_logs=[log], checkpoint_scores={}, unattributed_output=quarantine)
    run_once(store, "campaign", "team", business_logs=[log], checkpoint_scores={}, unattributed_output=quarantine)
    assert quarantine.exists()
    assert quarantine.read_text().count("hp-1") == 1
    assert store.load("campaign", "team")["checkpoints"] == {}


def test_worker_waits_for_settle_delay_before_scoring_window(tmp_path):
    log = tmp_path / "business.jsonl"
    rows = [{"time": "2026-11-15T00:00:59Z", "alert_type": "honeypot", "event_id": "hp-1", "checkpoint_id": "flag-1"}]
    log.write_text("\n".join(json.dumps(row) for row in rows) + "\n")
    store = PenaltyStore(tmp_path / "ledger.json")
    current = datetime.fromisoformat("2026-11-15T00:01:59+00:00")
    run_once(store, "campaign", "team", business_logs=[log], checkpoint_scores={"flag-1": 100}, settle_delay_seconds=60, now=current)
    assert store.load("campaign", "team")["checkpoints"] == {}
    current = datetime.fromisoformat("2026-11-15T00:03:00+00:00")
    run_once(store, "campaign", "team", business_logs=[log], checkpoint_scores={"flag-1": 100}, settle_delay_seconds=60, now=current)
    assert "flag-1" in store.export()["checkpoints"]


_SUBMISSION_SCOPE = {
    "campaign_id": "campaign",
    "team_id": "team",
    "assignment_id": "assignment",
    "generation": 2,
}
_SNAPSHOT_NOW = datetime(2026, 11, 15, 0, 2, tzinfo=timezone.utc)


def _submission_time(second):
    return f"2026-11-15T00:00:{second:02d}Z"


def _submission(objective, second, **overrides):
    return {
        **_SUBMISSION_SCOPE,
        "id": f"submission-{objective}-{second}",
        "occurred_at": _submission_time(second),
        "objective_key": objective,
        "result": "correct",
        **overrides,
    }


def _submission_snapshot(*items, **overrides):
    return {
        **_SUBMISSION_SCOPE,
        "opened_at": _submission_time(1),
        "items": list(items),
        **overrides,
    }


def _honeypot(second, event_id, **fields):
    return {"time": _submission_time(second), "alert_type": "honeypot", "event_id": event_id, **fields}


def _write_business_log(path, rows):
    path.write_text("".join(json.dumps(row) + "\n" for row in rows), encoding="utf-8")
    return path


def _honeypot_ids(checkpoint):
    return [alert["dedup_key"].rsplit(":", 1)[-1] for alert in checkpoint["alerts"]]


def test_snapshot_attributes_business_events_to_open_left_closed_right_intervals(tmp_path):
    log = _write_business_log(tmp_path / "business.jsonl", [
        _honeypot(0, "before-open"),
        _honeypot(1, "at-open"),
        _honeypot(2, "after-open"),
        _honeypot(4, "at-first-submission"),
        _honeypot(5, "after-first-submission"),
        _honeypot(8, "at-second-submission"),
    ])
    store = PenaltyStore(tmp_path / "ledger.json")
    # Snapshot order does not determine interval order.
    snapshot = _submission_snapshot(_submission("flag-b", 8), _submission("flag-a", 4))
    run_once(store, "campaign", "team", business_logs=[log], submission_snapshot=snapshot,
             checkpoint_scores={"flag-a": 100, "flag-b": 100}, now=_SNAPSHOT_NOW)

    checkpoints = store.export()["checkpoints"]
    assert set(checkpoints) == {"flag-a", "flag-b"}
    assert sorted(_honeypot_ids(checkpoints["flag-a"])) == ["after-open", "at-first-submission"]
    assert sorted(_honeypot_ids(checkpoints["flag-b"])) == ["after-first-submission", "at-second-submission"]


def test_snapshot_splits_paths_before_scan_aggregation(tmp_path):
    log = _write_business_log(tmp_path / "business.jsonl", [
        {"time": _submission_time(3 if i < 10 else 5), "remote_addr": "192.0.2.1",
         "request_uri": f"/catalog/item-{i}"}
        for i in range(20)
    ])
    # All twenty paths share a detector bucket and would alert if scanned together.
    assert analyze_logs([log])["rule_counts"] == {"scan": 1}
    store = PenaltyStore(tmp_path / "ledger.json")
    snapshot = _submission_snapshot(_submission("flag-a", 4), _submission("flag-b", 8))
    run_once(store, "campaign", "team", business_logs=[log], submission_snapshot=snapshot,
             checkpoint_scores={"flag-a": 100, "flag-b": 200}, now=_SNAPSHOT_NOW)

    checkpoints = store.export()["checkpoints"]
    assert set(checkpoints) == {"flag-a", "flag-b"}
    for flag, score in [("flag-a", 100), ("flag-b", 200)]:
        assert checkpoints[flag]["alerts"] == []
        assert checkpoints[flag]["adjusted_score"] == score


def test_snapshot_ignores_out_of_scope_and_noncorrect_submissions(tmp_path):
    log = _write_business_log(tmp_path / "business.jsonl", [
        _honeypot(2, "before-ignored-submissions"),
        _honeypot(9, "after-ignored-submissions"),
    ])
    store = PenaltyStore(tmp_path / "ledger.json")
    valid = _submission("flag-a", 10)
    snapshot = _submission_snapshot(
        _submission("other-campaign", 3, campaign_id="other"),
        _submission("other-team", 4, team_id="other"),
        _submission("other-assignment", 5, assignment_id="other"),
        _submission("old-generation", 6, generation=1),
        _submission("incorrect", 7, result="incorrect"),
        _submission("flag-a", 8, result="already_solved"),
        valid,
    )
    run_once(store, "campaign", "team", business_logs=[log], submission_snapshot=snapshot,
             checkpoint_scores={"flag-a": 100}, now=_SNAPSHOT_NOW)

    checkpoints = store.export()["checkpoints"]
    assert set(checkpoints) == {"flag-a"}
    checkpoint = checkpoints["flag-a"]
    assert checkpoint["submission_lock"]["submission_id"] == valid["id"]
    assert sorted(_honeypot_ids(checkpoint)) == ["after-ignored-submissions", "before-ignored-submissions"]


def test_snapshot_prefers_explicit_checkpoint_and_preserves_locks_across_restart(tmp_path):
    rows = [
        _honeypot(2, "inferred-flag-a"),
        _honeypot(3, "explicit-flag-b", checkpoint_id="flag-b"),
        _honeypot(5, "inferred-flag-b"),
    ]
    log = _write_business_log(tmp_path / "business.jsonl", rows)
    state = tmp_path / "ledger.json"
    store = PenaltyStore(state)
    first = _submission("flag-a", 4)
    second = _submission("flag-b", 8)
    options = dict(business_logs=[log], submission_snapshot=_submission_snapshot(first, second),
                   checkpoint_scores={"flag-a": 100, "flag-b": 200}, now=_SNAPSHOT_NOW)
    run_once(store, "campaign", "team", **options)

    locked = store.export()
    flag_a = locked["checkpoints"]["flag-a"]
    flag_b = locked["checkpoints"]["flag-b"]
    assert _honeypot_ids(flag_a) == ["inferred-flag-a"]
    assert sorted(_honeypot_ids(flag_b)) == ["explicit-flag-b", "inferred-flag-b"]
    assert flag_a["submission_lock"]["submission_id"] == first["id"]
    assert flag_b["submission_lock"]["submission_id"] == second["id"]

    _write_business_log(log, rows + [
        _honeypot(3, "late-arriving-flag-a"),
        _honeypot(6, "late-arriving-flag-b"),
        _honeypot(9, "after-lock-explicit", checkpoint_id="flag-b"),
    ])
    restarted_store = PenaltyStore(state)
    updates = run_once(restarted_store, "campaign", "team", **options)
    assert all(not update["changed"] for update in updates)
    assert restarted_store.export() == locked


def test_snapshot_locks_zero_alert_checkpoint_at_full_score(tmp_path):
    store = PenaltyStore(tmp_path / "ledger.json")
    submission = _submission("flag-a", 4)
    [update] = run_once(store, "campaign", "team", submission_snapshot=_submission_snapshot(submission),
                        checkpoint_scores={"flag-a": 100}, now=_SNAPSHOT_NOW)

    checkpoint = store.export()["checkpoints"]["flag-a"]
    assert update["changed"]
    assert checkpoint["alerts"] == []
    assert checkpoint["penalty_ratio"] == 0
    assert checkpoint["adjusted_score"] == 100
    assert checkpoint["finalized"]
    lock = checkpoint["submission_lock"]
    assert lock["submission_id"] == submission["id"]
    assert lock["assignment_id"] == submission["assignment_id"]
    assert lock["generation"] == submission["generation"]
    assert datetime.fromisoformat(lock["submitted_at"]) == datetime.fromisoformat(submission["occurred_at"])


def test_snapshot_open_tail_does_not_deduct_business_score(tmp_path):
    log = _write_business_log(tmp_path / "business.jsonl", [_honeypot(5, "open-tail")])
    assert analyze_logs([log])["rule_counts"] == {"honeypot": 1}
    store = PenaltyStore(tmp_path / "ledger.json")
    snapshot = _submission_snapshot(_submission("flag-a", 4))
    run_once(store, "campaign", "team", business_logs=[log], submission_snapshot=snapshot,
             checkpoint_scores={"flag-a": 100, "flag-b": 200}, now=_SNAPSHOT_NOW)

    ledger = store.export()
    assert set(ledger["checkpoints"]) == {"flag-a"}
    assert ledger["checkpoints"]["flag-a"]["alerts"] == []
    assert ledger["checkpoints"]["flag-a"]["adjusted_score"] == 100
    assert ledger["competition"]["alerts"] == []
    assert ledger["total_penalty_ratio"] == 0


def test_tagged_open_checkpoint_is_replaced_by_its_final_window_without_double_count(tmp_path):
    log = _write_business_log(tmp_path / "business.jsonl", [
        _honeypot(3, "tagged", objective_key="flag-a"),
        _honeypot(5, "untagged-after-submit"),
    ])
    store = PenaltyStore(tmp_path / "ledger.json")
    options = dict(business_logs=[log], checkpoint_scores={"flag-a": 100}, now=_SNAPSHOT_NOW)
    run_once(store, "campaign", "team", submission_snapshot=_submission_snapshot(), **options)
    assert _honeypot_ids(store.export()["checkpoints"]["flag-a"]) == ["tagged"]

    run_once(store, "campaign", "team", submission_snapshot=_submission_snapshot(_submission("flag-a", 4)), **options)
    checkpoint = store.export()["checkpoints"]["flag-a"]
    assert checkpoint["finalized"]
    assert _honeypot_ids(checkpoint) == ["tagged"]
    assert checkpoint["adjusted_score"] == 90


def test_submission_grace_keeps_boundary_and_picks_up_late_evidence(tmp_path):
    log = tmp_path / "business.jsonl"
    state = tmp_path / "ledger.json"
    store = PenaltyStore(state)
    options = dict(business_logs=[log], checkpoint_scores={"flag-a": 100},
                   submission_snapshot=_submission_snapshot(_submission("flag-a", 4)),
                   settle_delay_seconds=10, finalize=True)
    _write_business_log(log, [_honeypot(3, "initial")])
    run_once(store, "campaign", "team", now=datetime.fromisoformat(_submission_time(13)), **options)
    provisional = store.export()["checkpoints"]["flag-a"]
    assert not provisional["finalized"]
    assert "submission_lock" not in provisional

    _write_business_log(log, [_honeypot(3, "initial"), _honeypot(4, "late"), _honeypot(5, "tail")])
    run_once(PenaltyStore(state), "campaign", "team", now=datetime.fromisoformat(_submission_time(14)), **options)
    locked = store.export()["checkpoints"]["flag-a"]
    assert locked["finalized"]
    assert "submission_lock" in locked
    assert sorted(_honeypot_ids(locked)) == ["initial", "late"]


def test_bad_snapshot_does_not_prevent_telemetry_settlement(tmp_path, monkeypatch, caplog):
    snapshot = tmp_path / "submissions.json"
    snapshot.write_text(json.dumps(_submission_snapshot(_submission("flag-a", 4), _submission("flag-b", 4))))
    telemetry = _write_business_log(tmp_path / "telemetry.jsonl", [{
        "time": _submission_time(3),
        "process_exec": {"process": {"binary": "/usr/bin/crontab", "arguments": "-l", "docker": "demo", "exec_id": "example"}},
    }])
    state = tmp_path / "ledger.json"
    monkeypatch.setattr("sys.argv", ["penalty_worker", "--once", "--state", str(state),
                                    "--campaign-id", "campaign", "--team-id", "team",
                                    "--submission-state", str(snapshot), "--telemetry-event", str(telemetry),
                                    "--settle-delay", "0"])
    assert main() == 1
    assert "same submission timestamp" in caplog.text
    ledger = PenaltyStore(state).export()
    assert not ledger["checkpoints"]
    assert ledger["competition"]["alerts"]


def test_snapshot_can_use_a_submission_team_distinct_from_ledger_team(tmp_path):
    log = _write_business_log(tmp_path / "business.jsonl", [_honeypot(3, "in-window")])
    store = PenaltyStore(tmp_path / "ledger.json")
    submission = _submission("flag-a", 4, team_id="red-team")
    snapshot = _submission_snapshot(submission, team_id="red-team")
    run_once(store, "campaign", "team", business_logs=[log], submission_snapshot=snapshot,
             submission_team_id="red-team", checkpoint_scores={"flag-a": 100}, now=_SNAPSHOT_NOW)

    ledger = store.export()
    assert ledger["team_id"] == "team"
    checkpoint = ledger["checkpoints"]["flag-a"]
    assert checkpoint["submission_lock"]["submission_id"] == submission["id"]
    assert _honeypot_ids(checkpoint) == ["in-window"]


def test_exported_honeypot_episodes_split_at_submissions_and_respect_generation(tmp_path):
    export = tmp_path / "honeypot.jsonl"
    interactions = [
        {"time": _submission_time(second), "generation": generation,
         "honeypot": {"node": "decoy", "source_ip": "192.0.2.10"}}
        for generation, second in [(2, 2), (2, 3), (2, 6), (1, 3)]
    ]
    export.write_text("".join(json.dumps(event) + "\n" for event in interactions))
    store = PenaltyStore(tmp_path / "ledger.json")
    snapshot = _submission_snapshot(_submission("flag-a", 4), _submission("flag-b", 8))
    run_once(store, "campaign", "team", business_logs=[export], submission_snapshot=snapshot,
             checkpoint_scores={"flag-a": 100, "flag-b": 100}, now=_SNAPSHOT_NOW)

    checkpoints = store.export()["checkpoints"]
    flag_a, flag_b = checkpoints["flag-a"]["alerts"], checkpoints["flag-b"]["alerts"]
    assert [alert["occurrence_count"] for alert in flag_a] == [2]
    assert [alert["occurrence_count"] for alert in flag_b] == [1]
    assert checkpoints["flag-a"]["adjusted_score"] == 90
