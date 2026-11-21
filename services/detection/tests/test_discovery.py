import threading
from urllib.error import HTTPError, URLError

import pytest

from test_service import event, scope, store_at


class Platform:
    """Directory, generation catalog and export of one campaign, with call accounting."""

    def __init__(self, environments, catalog, frames=None, failure=None):
        self.environments = environments
        self.catalog = catalog
        self.export = frames or {}
        self.failure = failure
        self.exports = []

    def get(self, path, **query):
        if path.endswith("/analysis/environments"):
            return {"environments": self.environments}
        if self.failure and path.endswith("/generations"):
            raise self.failure
        aid = path.split("/")[3]
        return {"generations": [{"assignment_id": aid, **row} for row in self.catalog.get(aid, [])]}

    def frames(self, path, **query):
        aid = path.split("/")[3]
        self.exports.append((aid, query["generation"]))
        page = self.export.get((aid, query["generation"]), complete_page())
        return iter(page(len(self.exports)) if callable(page) else page)


def complete_page(events=(), cursor="tail"):
    frames = [{"type": "event", "event_id": e["event_id"], "event": e} for e in events]
    return frames + [{"type": "checkpoint", "count": len(frames), "complete": True, "resume_cursor": cursor}]


def environment(aid, generation=0, retired=False):
    return {"campaign_id": "c", "assignment_id": aid, "generation": generation, "retired": retired}


def run(platform, store, business=None):
    from detection.app.discovery import sync
    sync(platform, store, "c", threading.Event(), business=business)


def states(store):
    return {(row["assignment_id"], row["generation"]): (row["state"], row["error"]) for row in store.sources()}


RUNNING = {"generation": 0, "started_at": "2026-11-21T00:00:00Z", "topology": "t", "released": False}
ENDED = {**RUNNING, "ended_at": "2026-11-21T01:00:00Z"}
SEALABLE = {**ENDED, "released": True}


def test_undeployed_environment_is_pending_and_never_exported(tmp_path):
    store = store_at(tmp_path / "db")
    platform = Platform([environment("never")], {"never": []})
    run(platform, store)
    assert platform.exports == []
    assert states(store) == {("never", 0): ("pending", None)}


def test_running_generation_is_polled_every_round(tmp_path):
    store = store_at(tmp_path / "db")
    platform = Platform([environment("a")], {"a": [RUNNING]}, {("a", 0): complete_page([event(1)])})
    run(platform, store)
    run(platform, store)
    assert platform.exports == [("a", 0), ("a", 0)]
    assert states(store) == {("a", 0): ("active", None)}


def test_ended_but_unreleased_generation_keeps_draining(tmp_path):
    store = store_at(tmp_path / "db")
    platform = Platform([environment("a")], {"a": [ENDED]})
    run(platform, store)
    run(platform, store)
    assert len(platform.exports) == 2
    assert states(store) == {("a", 0): ("draining", None)}


def test_released_generation_is_sealed_after_one_complete_poll_then_skipped(tmp_path):
    store = store_at(tmp_path / "db")
    platform = Platform([environment("a")], {"a": [SEALABLE]}, {("a", 0): complete_page([event(1)])})
    run(platform, store)
    assert states(store) == {("a", 0): ("sealed", None)}
    assert len(store.query(scope("a"))["alerts"]) == 1
    run(platform, store)
    assert len(platform.exports) == 1


def test_incomplete_page_never_seals(tmp_path):
    store = store_at(tmp_path / "db")
    def partial(call):
        return [{"type": "checkpoint", "count": 0, "complete": False, "next_cursor": f"more-{call}"}]
    platform = Platform([environment("a")], {"a": [SEALABLE]}, {("a", 0): partial})
    run(platform, store)
    assert states(store) == {("a", 0): ("draining", "catching_up")}


def test_generation_missing_from_the_catalog_is_pending_while_others_are_read(tmp_path):
    store = store_at(tmp_path / "db")
    platform = Platform([environment("a", generation=1)], {"a": [{**SEALABLE, "generation": 0}]})
    run(platform, store)
    assert states(store) == {("a", 0): ("sealed", None), ("a", 1): ("pending", None)}
    assert platform.exports == [("a", 0)]


def test_business_source_is_still_read_for_sealed_generations(tmp_path):
    store = store_at(tmp_path / "db")
    seen = []
    platform = Platform([environment("a")], {"a": [SEALABLE]})
    run(platform, store, business=seen.append)
    run(platform, store, business=seen.append)
    assert len(seen) == 2


@pytest.mark.parametrize("failure,code", [
    (HTTPError("u", 404, "x", {}, None), "not_found"),
    (HTTPError("u", 403, "x", {}, None), "forbidden"),
    (HTTPError("u", 503, "x", {}, None), "unavailable"),
    (HTTPError("u", 429, "x", {}, None), "unavailable"),
    (URLError("refused"), "unreachable"),
    (TimeoutError(), "unreachable"),
    (ValueError("bad frame"), "protocol"),
    (KeyError("generations"), "malformed"),
])
def test_failures_are_classified_not_named_after_the_exception(tmp_path, failure, code):
    store = store_at(tmp_path / "db")
    run(Platform([environment("a")], {}, failure=failure), store)
    assert states(store)[("a", 0)][1] == code


def test_generation_catalog_for_another_assignment_is_a_protocol_error(tmp_path):
    store = store_at(tmp_path / "db")
    platform = Platform([environment("a")], {"a": [RUNNING]})
    original = platform.get
    platform.get = lambda path, **q: ({"generations": [{"assignment_id": "other", **RUNNING}]}
                                      if path.endswith("/generations") else original(path, **q))
    run(platform, store)
    assert states(store)[("a", 0)][1] == "protocol"


def test_retired_environment_is_sealed_once_released_even_without_an_end_time(tmp_path):
    """Admin archive or scenario retirement ends an environment without writing the catalog's ended_at."""
    store = store_at(tmp_path / "db")
    released = {**RUNNING, "released": True}
    platform = Platform([environment("a", retired=True)], {"a": [released]}, {("a", 0): complete_page([event(1)])})
    run(platform, store)
    assert states(store) == {("a", 0): ("sealed", None)}
    run(platform, store)
    assert len(platform.exports) == 1


def test_retired_environment_that_is_not_released_keeps_draining(tmp_path):
    store = store_at(tmp_path / "db")
    platform = Platform([environment("a", retired=True)], {"a": [RUNNING]})
    run(platform, store)
    run(platform, store)
    assert len(platform.exports) == 2
    assert states(store) == {("a", 0): ("draining", None)}


def test_release_without_retirement_or_end_does_not_seal(tmp_path):
    store = store_at(tmp_path / "db")
    platform = Platform([environment("a")], {"a": [{**RUNNING, "released": True}]})
    run(platform, store)
    assert states(store) == {("a", 0): ("active", None)}


def test_missing_retired_field_is_treated_as_not_retired(tmp_path):
    store = store_at(tmp_path / "db")
    bare = {"campaign_id": "c", "assignment_id": "a", "generation": 0}
    run(Platform([bare], {"a": [{**RUNNING, "released": True}]}), store)
    assert states(store) == {("a", 0): ("active", None)}
