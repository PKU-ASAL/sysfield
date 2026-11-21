import importlib.util
import json

from test_service import scope, store_at


def test_file_tail_preserves_partial_line_and_independent_checkpoint(tmp_path):
    assert importlib.util.find_spec("detection.adapter.business_logs") is not None, "business source missing"
    from detection.adapter.business_logs import consume_file
    path = tmp_path / "business.jsonl"
    first = {"event_id": "business-1", "time": "2026-11-21T00:00:00Z", "record": {"alert_type": "poc", "uri": "/?cmd=id"}}
    path.write_text(json.dumps(first) + "\n" + '{"event_id":')
    store = store_at(tmp_path / "db")
    consume_file(store, scope(), path)
    assert len(store.query(scope())["alerts"]) == 1
    assert store.checkpoint(scope()) is None
    consume_file(store, scope(), path)
    assert len(store.query(scope())["alerts"]) == 1
