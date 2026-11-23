import io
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
        page = page(len(self.exports)) if callable(page) else page
        if isinstance(page, Exception):
            def failing():
                raise page
                yield
            return failing()
        return iter(page)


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


def not_captured():
    """What the gateway answers while the archive holds nothing for a topology (ErrNotCaptured)."""
    return HTTPError("u", 404, "archive unavailable", {}, None)


def test_a_listed_generation_that_was_never_captured_is_pending_not_an_error(tmp_path):
    """The catalog lists every environment's generation 0 from creation, deployed or not."""
    store = store_at(tmp_path / "db")
    platform = Platform([environment("never-started")], {"never-started": [RUNNING]},
                        {("never-started", 0): not_captured()})
    run(platform, store)
    assert states(store) == {("never-started", 0): ("pending", None)}
    assert store.checkpoint(scope("never-started")) is None


def test_it_is_asked_again_every_round_and_becomes_active_once_something_is_captured(tmp_path):
    store = store_at(tmp_path / "db")
    platform = Platform([environment("a")], {"a": [RUNNING]},
                        {("a", 0): lambda call: not_captured() if call == 1 else complete_page([event(1)])})
    run(platform, store)
    assert states(store) == {("a", 0): ("pending", None)}
    run(platform, store)
    assert states(store) == {("a", 0): ("active", None)}
    assert len(store.query(scope("a"))["alerts"]) == 1


def test_a_404_after_data_was_read_is_an_error_because_the_archive_vanished(tmp_path):
    store = store_at(tmp_path / "db")
    platform = Platform([environment("a")], {"a": [RUNNING]},
                        {("a", 0): lambda call: complete_page([event(1)]) if call == 1 else not_captured()})
    run(platform, store)
    run(platform, store)
    assert states(store) == {("a", 0): ("active", "not_found")}
    assert store.checkpoint(scope("a")) == "tail"
    assert len(store.query(scope("a"))["alerts"]) == 1


@pytest.mark.parametrize("failure,code", [
    (HTTPError("u", 403, "x", {}, None), "forbidden"),
    (HTTPError("u", 409, "x", {}, None), "rejected"),
    (HTTPError("u", 503, "x", {}, None), "unavailable"),
    (URLError("refused"), "unreachable"),
])
def test_only_not_found_means_not_captured_other_failures_stay_errors(tmp_path, failure, code):
    store = store_at(tmp_path / "db")
    run(Platform([environment("a")], {"a": [RUNNING]}, {("a", 0): failure}), store)
    # No data was ever read, so there is no lifecycle state to report beyond "unknown".
    assert states(store)[("a", 0)] == ("unknown", code)


def test_business_logs_are_not_read_for_a_generation_that_was_never_captured(tmp_path):
    store = store_at(tmp_path / "db")
    seen = []
    platform = Platform([environment("a")], {"a": [RUNNING]}, {("a", 0): not_captured()})
    run(platform, store, business=seen.append)
    assert seen == [] and states(store) == {("a", 0): ("pending", None)}


def test_business_logs_are_read_once_the_generation_has_been_captured(tmp_path):
    store = store_at(tmp_path / "db")
    seen = []
    run(Platform([environment("a")], {"a": [RUNNING]}, {("a", 0): complete_page([event(1)])}), store, business=seen.append)
    assert len(seen) == 1


def test_mixed_environments_only_the_started_ones_have_data_and_nothing_is_an_error(tmp_path):
    store = store_at(tmp_path / "db")
    environments = [environment(f"e{i}") for i in range(5)]
    catalog = {f"e{i}": [RUNNING] for i in range(5)}
    export = {(f"e{i}", 0): (complete_page([event(i)]) if i < 2 else not_captured()) for i in range(5)}
    run(Platform(environments, catalog, export), store)
    result = states(store)
    assert sorted(v[0] for v in result.values()) == ["active", "active", "pending", "pending", "pending"]
    assert all(error is None for _, error in result.values())


# ---- a stored cursor the gateway can no longer verify (gateway restart): 410 cursor_expired -------------------------


def gone(body=b'{"error":"cursor_expired"}'):
    """What the gateway answers for a cursor whose signature it cannot verify."""
    return HTTPError("u", 410, "gone", {}, io.BytesIO(body))


class Scripted(Platform):
    """An export whose answers are scripted per request; ``queries`` records what was asked."""

    def __init__(self, *args, script, **kwargs):
        super().__init__(*args, **kwargs)
        self.script = list(script)
        self.queries = []

    def frames(self, path, **query):
        self.queries.append(dict(query))
        step = self.script.pop(0) if self.script else complete_page()
        step = step(query) if callable(step) else step
        if isinstance(step, Exception):
            def failing():
                raise step
                yield
            return failing()
        return iter(step)


def source_row(store, aid="a"):
    return next(row for row in store.sources() if row["assignment_id"] == aid)


def alert_counts(store, aid="a"):
    return {alert["id"]: alert["occurrence_count"] for alert in store.query(scope(aid))["alerts"]}


def test_an_expired_cursor_is_dropped_and_the_source_is_read_from_the_beginning_in_the_same_round(tmp_path):
    store = store_at(tmp_path / "db")
    platform = Scripted([environment("a")], {"a": [RUNNING]}, script=[
        complete_page([event(1), event(2)], cursor="c1"),
        lambda query: gone(),
        complete_page([event(1), event(2), event(3)], cursor="c2"),
    ])
    run(platform, store)
    assert store.checkpoint(scope("a")) == "c1"
    run(platform, store)
    assert [query.get("cursor") for query in platform.queries] == [None, "c1", None]
    assert store.checkpoint(scope("a")) == "c2"
    row = source_row(store)
    assert (row["state"], row["error"]) == ("active", None)
    assert row["cursor_resets"] == 1 and row["last_cursor_reset"]


def test_rereading_after_a_reset_gives_the_alerts_of_an_uninterrupted_read(tmp_path):
    healed = store_at(tmp_path / "healed")
    platform = Scripted([environment("a")], {"a": [RUNNING]}, script=[
        complete_page([event(1), event(2)], cursor="c1"),
        lambda query: gone(),
        complete_page([event(1), event(2), event(3)], cursor="c2"),
    ])
    run(platform, healed)
    run(platform, healed)
    straight = store_at(tmp_path / "straight")
    run(Scripted([environment("a")], {"a": [RUNNING]}, script=[complete_page([event(1), event(2), event(3)], cursor="c2")]), straight)
    assert alert_counts(healed) == alert_counts(straight) and alert_counts(healed)
    assert list(alert_counts(healed).values()) == [3], "events 1 and 2 appear in both reads and are counted once"


@pytest.mark.parametrize("failure", [
    lambda: HTTPError("u", 400, "bad", {}, io.BytesIO(b'{"error":"invalid or mismatched export cursor"}')),
    lambda: gone(b'{"error":"something_else"}'),
    lambda: gone(b"not json at all"),
    lambda: gone(b""),
    lambda: gone(b'["cursor_expired"]'),
    lambda: HTTPError("u", 410, "gone", {}, None),
])
def test_only_a_410_cursor_expired_is_healed_everything_else_stays_rejected(tmp_path, failure):
    store = store_at(tmp_path / "db")
    platform = Scripted([environment("a")], {"a": [RUNNING]}, script=[complete_page([event(1)], cursor="c1"), lambda query: failure()])
    run(platform, store)
    run(platform, store)
    row = source_row(store)
    assert row["error"] == "rejected" and row["cursor_resets"] == 0
    assert store.checkpoint(scope("a")) == "c1", "the stored cursor is kept"
    assert len(platform.queries) == 2


def test_a_410_on_the_request_without_a_cursor_is_an_error_and_does_not_loop(tmp_path):
    store = store_at(tmp_path / "db")
    platform = Scripted([environment("a")], {"a": [RUNNING]}, script=[
        complete_page([event(1)], cursor="c1"), lambda query: gone(), lambda query: gone()])
    run(platform, store)
    run(platform, store)
    assert [query.get("cursor") for query in platform.queries] == [None, "c1", None]
    row = source_row(store)
    assert row["error"] == "rejected" and row["cursor_resets"] == 1
    assert store.checkpoint(scope("a")) is None


def test_a_source_is_reset_at_most_once_per_round(tmp_path):
    store = store_at(tmp_path / "db")
    more = [{"type": "checkpoint", "count": 0, "complete": False, "next_cursor": "n1"}]
    platform = Scripted([environment("a")], {"a": [RUNNING]}, script=[
        complete_page([event(1)], cursor="c1"), lambda query: gone(), more, lambda query: gone()])
    run(platform, store)
    run(platform, store)
    assert [query.get("cursor") for query in platform.queries] == [None, "c1", None, "n1"]
    row = source_row(store)
    assert row["error"] == "rejected" and row["cursor_resets"] == 1


def test_a_reset_source_that_then_answers_404_is_an_error_not_pending(tmp_path):
    """Data was read before the reset, so an archive that now holds nothing is a vanished archive."""
    store = store_at(tmp_path / "db")
    platform = Scripted([environment("a")], {"a": [RUNNING]}, script=[
        complete_page([event(1)], cursor="c1"), lambda query: gone(), lambda query: not_captured()])
    run(platform, store)
    run(platform, store)
    row = source_row(store)
    assert (row["state"], row["error"]) == ("active", "not_found")


def test_other_sources_of_the_round_are_not_reset_by_one_expired_cursor(tmp_path):
    store = store_at(tmp_path / "db")
    platform = Scripted([environment("a"), environment("b")], {"a": [RUNNING], "b": [RUNNING]}, script=[
        complete_page([event(1)], cursor="ca"), complete_page([event(1)], cursor="cb"),
        lambda query: gone(), complete_page([event(1)], cursor="ca2"), complete_page([event(1)], cursor="cb2")])
    run(platform, store)
    run(platform, store)
    assert source_row(store, "a")["cursor_resets"] == 1 and source_row(store, "b")["cursor_resets"] == 0
    assert store.checkpoint(scope("a")) == "ca2" and store.checkpoint(scope("b")) == "cb2"


def test_pending_and_sealed_sources_report_no_resets_and_are_untouched(tmp_path):
    store = store_at(tmp_path / "db")
    platform = Scripted([environment("done"), environment("never")], {"never": [], "done": [SEALABLE]},
                        script=[complete_page([event(1)], cursor="c1")])
    run(platform, store)
    run(platform, store)
    assert [query.get("cursor") for query in platform.queries] == [None]
    assert states(store) == {("never", 0): ("pending", None), ("done", 0): ("sealed", None)}
    assert all(row["cursor_resets"] == 0 and row["last_cursor_reset"] is None for row in store.sources())
