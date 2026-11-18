import json

import pytest

from scripts.blue_team.penalty_contract import PenaltyStore, apply_window, new_ledger
from scripts.blue_team.penalty_worker import run_once


def alert(index, *, category="scan", source="business", severity="medium", checkpoint_id=None):
    row = {
        "id": f"a-{index}",
        "source": source,
        "category": category,
        "severity": severity,
        "window_id": f"{category}:{index}",
        "window_seconds": {"scan": 10, "poc": 30, "honeypot": 60, "behavior": 30}[category],
        "dedup_key": f"{category}:dedup:{index}",
    }
    if checkpoint_id is not None:
        row["checkpoint_id"] = checkpoint_id
    return row


def test_checkpoint_penalty_changes_version_and_exposes_fixed_reason():
    ledger = new_ledger("campaign", "team")
    rows = [alert(i, checkpoint_id="flag-1") for i in range(101)]
    ledger, update = apply_window(
        ledger,
        alerts=rows,
        window_id="scan:100",
        scope="checkpoint",
        checkpoint_id="flag-1",
        checkpoint_score=100,
    )
    assert update["changed"] is True
    assert ledger["version"] == 1
    assert update["penalty_ratio"] == 0.05
    assert update["reasons"]["checkpoint.scan.threshold_101"]["reason"] == "扫描有效窗口达到 101 个，超过 101 个阈值"
    assert ledger["checkpoints"]["flag-1"]["adjusted_score"] == 95


def test_behavior_is_cumulative_competition_penalty_and_capped_at_thirty_percent():
    ledger = new_ledger("campaign", "team")
    rows = [alert(i, category="behavior", source="telemetry", severity="critical") for i in range(20)]
    ledger, update = apply_window(
        ledger,
        alerts=rows,
        window_id="behavior:0",
        scope="competition",
        competition_base_score=1000,
    )
    assert update["penalty_ratio"] == 0.30
    assert update["score"] is None
    assert ledger["competition"]["finalized"] is False
    assert ledger["competition"]["reasons"]["competition.behavior.threshold_100"]["effective_count"] == 100
    ledger, update = apply_window(
        ledger,
        alerts=[],
        window_id="behavior:final",
        scope="competition",
        finalize=True,
    )
    assert update["score"] == 700
    assert update["version"] == 2
    assert ledger["competition"]["finalized"] is True


def test_replaying_same_window_is_idempotent_and_does_not_bump_version(tmp_path):
    store = PenaltyStore(tmp_path / "penalty.json")
    rows = [alert(i, checkpoint_id="flag-1") for i in range(101)]
    _, first = store.apply(
        "campaign", "team", alerts=rows, window_id="scan:0", scope="checkpoint",
        checkpoint_id="flag-1", checkpoint_score=100,
    )
    _, second = store.apply(
        "campaign", "team", alerts=rows, window_id="scan:0", scope="checkpoint",
        checkpoint_id="flag-1", checkpoint_score=100,
    )
    assert first["version"] == second["version"] == 1
    assert second["changed"] is False
    assert json.loads((tmp_path / "penalty.json").read_text())["version"] == 1


def test_business_alert_cannot_be_submitted_to_competition_scope():
    with pytest.raises(ValueError, match="belongs to checkpoint"):
        apply_window(
            new_ledger("campaign", "team"),
            alerts=[alert(1)],
            window_id="scan:0",
            scope="competition",
        )


def test_worker_replays_business_export_into_checkpoint(tmp_path):
    source = tmp_path / "access.jsonl"
    with source.open("w", encoding="utf-8") as stream:
        for index in range(20):
            stream.write(json.dumps({
                "record": {
                    "time": "2026-11-15T00:00:00Z",
                    "remote_addr": "10.0.0.7",
                    "request_uri": f"/path/{index}",
                }
            }) + "\n")
    store = PenaltyStore(tmp_path / "state.json")
    updates = run_once(
        store, "campaign", "team", business_logs=[source],
        checkpoint_id="flag-1", checkpoint_score=100,
    )
    assert len(updates) == 1
    assert store.export()["checkpoints"]["flag-1"]["windows"]


def test_replayed_window_can_update_evidence_without_changing_alert_identity():
    ledger = new_ledger("campaign", "team")
    first = alert(1, checkpoint_id="flag-1")
    first["occurrence_count"] = 1
    ledger, _ = apply_window(
        ledger, alerts=[first], window_id="scan:0", scope="checkpoint",
        checkpoint_id="flag-1", checkpoint_score=100,
    )
    second = dict(first)
    second["occurrence_count"] = 2
    second["evidence_count"] = 2
    ledger, update = apply_window(
        ledger, alerts=[second], window_id="scan:0", scope="checkpoint",
        checkpoint_id="flag-1", checkpoint_score=100,
    )
    assert update["changed"] is False
    assert ledger["checkpoints"]["flag-1"]["alerts"][0]["occurrence_count"] == 2
