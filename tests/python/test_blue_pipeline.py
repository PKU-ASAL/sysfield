import json
from pathlib import Path

from scripts.blue_team.business_rules import analyze_logs
from scripts.blue_team.export_client import ExportCache
from scripts.blue_team.penalty_contract import PenaltyStore
from scripts.blue_team.penalty_worker import run_once
from scripts.blue_team.telemetry_rules import analyze_events


class FakeExportTransport:
    def __init__(self, frames):
        self.frames = frames
        self.calls = []

    def get(self, url, cursor=None):
        self.calls.append((url, cursor))
        return self.frames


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
    frames = [
        {"type": "event", "event_id": "e1", "event": {"time": "2026-11-15T00:00:00Z"}},
        {"type": "checkpoint", "complete": True},
    ]
    transport = FakeExportTransport(frames)
    cache = ExportCache(tmp_path / "state.json", tmp_path / "events", transport=transport)
    [output] = cache.pull_once(["https://example.test/v1/assignments/a/observations/export"])
    cache.pull_once(["https://example.test/v1/assignments/a/observations/export"])
    assert len(output.read_text().splitlines()) == 1
    assert len(transport.calls) == 2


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
    from datetime import datetime, timezone
    current = datetime.fromisoformat("2026-11-15T00:01:59+00:00")
    run_once(store, "campaign", "team", business_logs=[log], checkpoint_scores={"flag-1": 100}, settle_delay_seconds=60, now=current)
    assert store.load("campaign", "team")["checkpoints"] == {}
    current = datetime.fromisoformat("2026-11-15T00:03:00+00:00")
    run_once(store, "campaign", "team", business_logs=[log], checkpoint_scores={"flag-1": 100}, settle_delay_seconds=60, now=current)
    assert "flag-1" in store.export()["checkpoints"]
