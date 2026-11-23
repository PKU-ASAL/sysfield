import importlib.util
import json

import pytest


def store_at(path):
    assert importlib.util.find_spec("detection") is not None, "detection service is missing"
    from detection.adapter.sqlite import Store
    return Store(path, "test-cursor-secret-32-characters!!")


def event(number, command="nmap", at="2026-11-21T00:00:01Z"):
    return {"event_id": str(number), "time": at, "process_exec": {
        "process": {"docker": "container-one", "binary": command,
                    "arguments": "-sT 10.0.0.1", "exec_id": str(number)}}}


def scope(assignment="a", generation=0):
    return {"campaign_id": "c", "assignment_id": assignment, "generation": generation}


def test_resume_and_replay_preserve_alert_identity(tmp_path):
    store = store_at(tmp_path / "state.db")
    store.consume(scope(), [event(1)], "cursor-1")
    first = store.query(scope())
    assert len(first["alerts"]) == 1
    store.close()
    store = store_at(tmp_path / "state.db")
    store.consume(scope(), [event(1), event(2)], "cursor-2")
    second = store.query(scope())
    assert second["alerts"][0]["id"] == first["alerts"][0]["id"]
    assert second["alerts"][0]["occurrence_count"] == 2
    assert store.checkpoint(scope()) == "cursor-2"
    changes = store.query(scope(), after=first["next_cursor"])
    assert len(changes["alerts"]) == 1
    assert changes["alerts"][0]["revision"] > first["alerts"][0]["revision"]


def test_generation_and_assignment_isolate_reused_container(tmp_path):
    store = store_at(tmp_path / "state.db")
    for identity in [scope(), scope("b"), scope(generation=1)]:
        store.consume(identity, [event(1)], "cursor")
    alerts = store.query({"campaign_id": "c"})["alerts"]
    assert len(alerts) == 3
    assert len({row["id"] for row in alerts}) == 3


def test_transaction_rolls_back_invalid_event_and_cursor(tmp_path):
    store = store_at(tmp_path / "state.db")
    with pytest.raises(ValueError):
        store.consume(scope(), [event(1), {"event_id": "bad", "time": "invalid"}], "bad")
    assert store.checkpoint(scope()) is None
    assert store.query(scope())["alerts"] == []


def test_snapshot_pagination_and_changes_do_not_lose_mutation(tmp_path):
    store = store_at(tmp_path / "state.db")
    store.consume(scope(), [event(1), event(2, "cat", "2026-11-21T00:01:01Z")], "one")
    store.consume(scope("b"), [event(1)], "one")
    page = store.query({"campaign_id": "c"}, limit=1)
    assert page["has_more"]
    store.consume(scope(), [event(3)], "two")
    follow = store.query({"campaign_id": "c"}, after=page["next_cursor"], limit=10)
    assert not follow["has_more"]
    changes = store.query({"campaign_id": "c"}, after=follow["next_cursor"])
    assert changes["alerts"][0]["occurrence_count"] == 2
    with pytest.raises(ValueError):
        store.query({"campaign_id": "other"}, after=page["next_cursor"])
    with pytest.raises(ValueError):
        store.query({"campaign_id": "c"}, after=page["next_cursor"] + "x")


def test_threshold_crosses_pages_and_rejects_identity_reuse(tmp_path):
    store = store_at(tmp_path / "state.db")
    rows = [{"event_id": str(index), "time": "2026-11-21T00:00:01Z",
             "record": {"node": "portal", "uri": f"/path-{index}"}} for index in range(20)]
    store.consume(scope(), rows[:10], "one")
    assert store.query(scope())["alerts"] == []
    store.consume(scope(), rows[10:], "two")
    assert store.query(scope())["alerts"][0]["category"] == "scan"
    with pytest.raises(ValueError):
        store.consume(scope(), [{**rows[0], "record": {"uri": "/changed"}}], "three")
    assert store.checkpoint(scope()) == "two"


def test_business_checkpoint_attribution_does_not_partition_scenario_alerts(tmp_path):
    store = store_at(tmp_path / "db")
    rows = [{"event_id": str(index), "time": "2026-11-21T00:00:01Z",
             "record": {"node": "portal", "uri": f"/path-{index}", "checkpoint_id": f"flag-{index % 2}"}}
            for index in range(20)]
    store.consume(scope(), rows, "one")
    alerts = store.query(scope())["alerts"]
    assert len(alerts) == 1
    assert not alerts[0].get("checkpoint_id")


def test_same_process_seen_in_later_hook_is_not_counted_again(tmp_path):
    store = store_at(tmp_path / "db")
    first = event(1)
    later = {"event_id": "2", "time": "2026-11-21T00:01:01Z",
             "process_kprobe": {"process": first["process_exec"]["process"]}}
    store.consume(scope(), [first], "one")
    store.consume(scope(), [later], "two")
    assert len(store.query(scope())["alerts"]) == 1


def test_unrelated_telemetry_is_not_retained(tmp_path):
    import sqlite3
    path = tmp_path / "db"
    store = store_at(path)
    store.consume(scope(), [event(1, "/bin/true")], "one")
    with sqlite3.connect(path) as db:
        assert db.execute("SELECT count(*) FROM events").fetchone()[0] == 0


def test_business_windows_use_occurrence_time_not_collection_time(tmp_path):
    store = store_at(tmp_path / "db")
    rows = [{"event_id": str(index), "time": f"2026-11-21T00:{index:02}:01Z",
             "record": {"time": "2026-11-21T00:00:01Z", "node": "portal", "uri": f"/path-{index}"}}
            for index in range(20)]
    store.consume(scope(), rows, "one")
    assert len(store.query(scope())["alerts"]) == 1


def test_alert_snapshot_contains_transactional_source_health(tmp_path):
    store = store_at(tmp_path / "db")
    store.consume(scope(), [event(1)], "page", caught_up=False)
    page = store.query(scope())
    assert page["sources"][0]["error"] == "catching_up"


def test_source_state_is_persisted_with_the_checkpoint(tmp_path):
    store = store_at(tmp_path / "db")
    store.consume(scope(), [event(1)], "one")
    assert store.sources()[0]["state"] == "active"
    store.consume(scope(), [event(2)], "two", state="draining")
    assert store.sources()[0]["state"] == "draining"
    store.consume(scope(), [], "three", state="sealed")
    assert store.sources()[0]["state"] == "sealed"
    assert store.state(scope()) == "sealed"


def test_failure_keeps_lifecycle_state_and_records_the_class(tmp_path):
    store = store_at(tmp_path / "db")
    store.consume(scope(), [event(1)], "one", state="draining")
    store.failed(scope(), "unavailable")
    row = store.sources()[0]
    assert (row["state"], row["error"]) == ("draining", "unavailable")
    assert store.checkpoint(scope()) == "one"


def test_pending_marks_an_undeployed_generation_without_error(tmp_path):
    store = store_at(tmp_path / "db")
    store.mark_pending(scope("never"))
    row = store.sources()[0]
    assert (row["state"], row["error"], row["updated_at"]) == ("pending", None, None)
    assert store.checkpoint(scope("never")) is None


def test_pending_never_overwrites_a_source_that_has_data(tmp_path):
    store = store_at(tmp_path / "db")
    store.consume(scope(), [event(1)], "one")
    store.mark_pending(scope())
    row = store.sources()[0]
    assert row["state"] == "active" and row["updated_at"]
    assert store.checkpoint(scope()) == "one"


def test_pending_clears_a_stale_failure(tmp_path):
    store = store_at(tmp_path / "db")
    store.failed(scope(), "not_found")
    store.mark_pending(scope())
    assert store.sources()[0]["error"] is None


def test_database_from_before_source_state_is_upgraded_in_place(tmp_path):
    import sqlite3
    path = tmp_path / "db"
    store = store_at(path)
    store.consume(scope(), [event(1)], "one")
    store.close()
    with sqlite3.connect(path) as db:
        db.executescript("ALTER TABLE sources RENAME TO old; CREATE TABLE sources(scope TEXT PRIMARY KEY,cursor TEXT,updated TEXT,error TEXT);"
                         "INSERT INTO sources SELECT scope,cursor,updated,error FROM old; DROP TABLE old;")
    store = store_at(path)
    row = store.sources()[0]
    assert row["state"] == "active"
    assert store.checkpoint(scope()) == "one"


def _within(seconds, call):
    """Run ``call`` on another thread; return (finished, result)."""
    import threading
    box = {}
    thread = threading.Thread(target=lambda: box.setdefault("value", call()), daemon=True)
    thread.start()
    thread.join(seconds)
    return not thread.is_alive(), box.get("value")


def test_reads_do_not_wait_for_a_long_running_write(tmp_path):
    """A slow ingest batch must not stall /v1/sources or /v1/alerts."""
    import threading
    store = store_at(tmp_path / "state.db")
    store.consume(scope(), [event(1)], "cursor-1")
    release, entered = threading.Event(), threading.Event()

    def slow_batch():
        yield event(2)
        entered.set()
        release.wait(30)
        yield event(3)

    writer = threading.Thread(target=lambda: store.consume(scope(), slow_batch(), "cursor-2"), daemon=True)
    writer.start()
    assert entered.wait(10)
    try:
        done, sources = _within(3, store.sources)
        assert done, "sources() blocked behind the open write transaction"
        assert [item["state"] for item in sources] == ["active"]
        done, page = _within(3, lambda: store.query(scope()))
        assert done, "query() blocked behind the open write transaction"
        # Readers see the last committed state, never the half-written batch.
        assert page["alerts"][0]["occurrence_count"] == 1
        assert store.checkpoint(scope()) == "cursor-1"
    finally:
        release.set()
        writer.join(10)
    assert store.query(scope())["alerts"][0]["occurrence_count"] == 3
    assert store.checkpoint(scope()) == "cursor-2"


def _telemetry(number, binary="nmap", arguments="-sT 10.0.0.1", at="2026-11-21T00:00:01Z", exec_id=None):
    return {"event_id": f"e{number:05d}", "time": at, "process_exec": {
        "process": {"docker": "container-one", "binary": binary, "arguments": arguments,
                    "exec_id": exec_id or f"x{number}"}}}


def _rows(store, table):
    return store.db.execute(f"SELECT count(*) FROM {table}").fetchone()[0]


def test_telemetry_events_are_aggregated_not_retained(tmp_path):
    store = store_at(tmp_path / "state.db")
    for batch in range(20):
        store.consume(scope(), [_telemetry(batch * 50 + n) for n in range(50)], f"cursor-{batch}")
    assert _rows(store, "events") == 0, "raw telemetry events must not be kept"
    alert = store.query(scope())["alerts"][0]
    assert alert["occurrence_count"] == 1000
    assert len(alert["evidence_refs"]) == 20


def test_redelivered_telemetry_is_counted_once_and_changed_content_is_rejected(tmp_path):
    store = store_at(tmp_path / "state.db")
    store.consume(scope(), [_telemetry(1), _telemetry(2)], "cursor-1")
    store.consume(scope(), [_telemetry(1), _telemetry(2), _telemetry(3)], "cursor-2")
    assert store.query(scope())["alerts"][0]["occurrence_count"] == 3
    with pytest.raises(ValueError, match="identity changed content"):
        store.consume(scope(), [_telemetry(1, arguments="-sT 10.0.0.2")], "cursor-3")
    assert store.checkpoint(scope()) == "cursor-2"


def test_a_late_event_with_a_lower_id_replaces_the_counted_duplicate_of_the_same_process(tmp_path):
    store = store_at(tmp_path / "state.db")
    store.consume(scope(), [_telemetry(5, exec_id="same")], "cursor-1")
    store.consume(scope(), [_telemetry(1, exec_id="same")], "cursor-2")
    # The first process hook seen owns the exec id; the later one is a duplicate hook and is not counted.
    assert store.query(scope())["alerts"][0]["occurrence_count"] == 1


def test_window_length_comes_from_the_policy(tmp_path, monkeypatch):
    import copy
    from detection.core import engine
    from detection.core.rules import telemetry_rules
    policy = copy.deepcopy(telemetry_rules.load_policy())
    policy["command_windows"]["window_seconds"] = 60
    policy["network_fanout"]["scoring_window_seconds"] = 60
    monkeypatch.setattr(engine, "policy", lambda: policy)
    store = store_at(tmp_path / "state.db")
    store.consume(scope(), [_telemetry(1, at="2026-11-21T00:00:01Z"), _telemetry(2, at="2026-11-21T00:00:45Z")], "c")
    alerts = store.query(scope())["alerts"]
    assert [alert["window_seconds"] for alert in alerts] == [60]
    assert alerts[0]["occurrence_count"] == 2


def test_reset_cursor_clears_only_the_checkpoint_and_keeps_state_and_data(tmp_path):
    store = store_at(tmp_path / "state.db")
    store.consume(scope(), [event(1)], "cursor-1")
    store.consume(scope("other"), [event(1)], "other-cursor")
    before = store.query(scope())["alerts"]
    store.reset_cursor(scope())
    assert store.checkpoint(scope()) is None and store.checkpoint(scope("other")) == "other-cursor"
    row = next(item for item in store.sources() if item["assignment_id"] == "a")
    assert (row["state"], row["error"], row["cursor_resets"]) == ("active", None, 1) and row["last_cursor_reset"]
    assert store.query(scope())["alerts"] == before
    store.consume(scope(), [event(1), event(2)], "cursor-2")
    assert store.query(scope())["alerts"][0]["occurrence_count"] == 2
    assert next(item for item in store.sources() if item["assignment_id"] == "a")["cursor_resets"] == 1


def test_database_from_before_cursor_resets_is_upgraded_in_place(tmp_path):
    import sqlite3
    store_at(tmp_path / "state.db").close()
    with sqlite3.connect(tmp_path / "state.db") as db:
        db.executescript("ALTER TABLE sources RENAME TO old; CREATE TABLE sources(scope TEXT PRIMARY KEY,cursor TEXT,updated TEXT,error TEXT,state TEXT);"
                         "INSERT INTO sources SELECT scope,cursor,updated,error,state FROM old; DROP TABLE old;")
        db.execute("INSERT INTO sources(scope,cursor,updated,state) VALUES('{\"assignment_id\":\"a\",\"campaign_id\":\"c\",\"generation\":0,\"source\":\"observation\"}','x','2026-11-21T00:00:00+00:00','active')")
    store = store_at(tmp_path / "state.db")
    row = store.sources()[0]
    assert row["cursor_resets"] == 0 and row["last_cursor_reset"] is None and row["state"] == "active"
