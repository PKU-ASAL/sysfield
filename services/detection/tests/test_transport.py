import importlib.util
import io

import pytest

from test_service import event, scope, store_at


def consumer():
    assert importlib.util.find_spec("detection.app.consume") is not None, "stream consumer missing"
    from detection.app.consume import consume_frames
    return consume_frames


def test_partial_frame_stream_does_not_commit(tmp_path):
    store = store_at(tmp_path / "db")
    consume = consumer()
    with pytest.raises(ValueError):
        consume(store, scope(), iter([{"type": "event", "event_id": "1", "event": event(1)}]))
    assert store.checkpoint(scope()) is None
    assert not store.query(scope())["alerts"]


def test_complete_checkpoint_commits_and_requires_resume(tmp_path):
    store = store_at(tmp_path / "db")
    consume = consumer()
    frames = [{"type": "event", "event_id": "1", "event": event(1)},
              {"type": "checkpoint", "complete": True, "count": 1, "resume_cursor": "tail", "snapshot": {"tail_sequence": 1}}]
    assert consume(store, scope(), iter(frames)) is True
    assert store.checkpoint(scope()) == "tail"
    assert len(store.query(scope())["alerts"]) == 1
    with pytest.raises(ValueError):
        consume(store, scope(), iter([frames[0]] + [{**frames[1], "resume_cursor": ""}]))


def test_unfinished_page_cannot_repeat_checkpoint(tmp_path):
    store = store_at(tmp_path / "db")
    consume = consumer()
    page = [{"type": "event", "event_id": "1", "event": event(1)},
            {"type": "checkpoint", "count": 1, "complete": False, "next_cursor": "same"}]
    consume(store, scope(), iter(page))
    with pytest.raises(ValueError):
        consume(store, scope(), iter(page))
    assert store.sources()[0]["error"] == "catching_up"


def test_query_http_requires_token_and_filters(tmp_path):
    assert importlib.util.find_spec("detection.adapter.http") is not None, "HTTP API missing"
    import json
    import threading
    from urllib.request import Request, urlopen
    from urllib.error import HTTPError
    from detection.adapter.http import server
    store = store_at(tmp_path / "db")
    store.consume(scope(), [event(1)], "tail")
    api = server(store, "a" * 32, "c", "127.0.0.1", 0)
    thread = threading.Thread(target=api.serve_forever)
    thread.start()
    try:
        url = f"http://127.0.0.1:{api.server_port}/v1/alerts?campaign_id=c"
        with pytest.raises(HTTPError) as rejected:
            urlopen(url)
        assert rejected.value.code == 401
        with urlopen(Request(url, headers={"Authorization": "Bearer " + "a" * 32})) as response:
            assert len(json.load(response)["alerts"]) == 1
    finally:
        api.shutdown()
        thread.join()
        api.server_close()
        store.close()
