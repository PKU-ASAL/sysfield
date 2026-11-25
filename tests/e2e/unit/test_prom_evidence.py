"""Pure helpers that read Prometheus series in the real-stack suites: a bounded retry and an evidence capture."""
import json

import pytest

from tests.e2e.support.prom_evidence import CAPTURES, capture_prometheus, wait_for_absence, wait_for_series


class Clock:
    def __init__(self):
        self.now = 0.0

    def __call__(self):
        return self.now

    def sleep(self, seconds):
        self.now += seconds


def test_a_series_that_appears_within_the_time_is_returned():
    clock, calls = Clock(), []

    def query(expr):
        calls.append(expr)
        return [{"metric": {}, "value": [0, "1"]}] if len(calls) >= 4 else []

    found = wait_for_series(query, "probe_success", what="probes", timeout=60, interval=5, clock=clock, sleep=clock.sleep)
    assert found and len(calls) == 4 and clock.now == 15


def test_a_series_that_never_appears_fails_after_the_short_timeout_with_the_last_reading():
    clock = Clock()
    with pytest.raises(AssertionError) as error:
        wait_for_series(lambda expr: [], "probe_success", what="worker-b probes", timeout=60, interval=5,
                        clock=clock, sleep=clock.sleep, context={"up": lambda: [{"value": [0, "0"]}]})
    assert clock.now == 60
    assert "worker-b probes" in str(error.value) and "60" in str(error.value) and "up=" in str(error.value)


def test_a_query_that_raises_does_not_end_the_wait_early():
    clock, calls = Clock(), []

    def query(expr):
        calls.append(1)
        if len(calls) < 3:
            raise OSError("prometheus restarting")
        return [1]

    assert wait_for_series(query, "x", what="x", timeout=60, interval=5, clock=clock, sleep=clock.sleep) == [1]


class FakeProm:
    def __init__(self, failing=()):
        self.failing, self.queries = set(failing), []

    def query(self, expr):
        self.queries.append(expr)
        if expr in self.failing:
            raise RuntimeError("boom")
        return [{"metric": {"__name__": expr}, "value": [0, "1"]}]

    def alerts(self):
        if "alerts" in self.failing:
            raise RuntimeError("no alerts")
        return [{"labels": {"alertname": "A"}, "state": "firing"}]

    def targets(self):
        if "targets" in self.failing:
            raise RuntimeError("collector unreachable")
        return '[{"targets": ["10.0.0.1:80"]}]'


def test_every_capture_is_written_as_json(tmp_path):
    result = capture_prometheus(tmp_path / "out", query=FakeProm().query, alerts=FakeProm().alerts, targets=FakeProm().targets)
    names = {path.name for path in (tmp_path / "out").iterdir()}
    assert names == {name for name, _ in CAPTURES} | {"ALERTS.json", "collector-targets.json"}
    assert all(state == "ok" for state in result.values())
    for path in (tmp_path / "out").iterdir():
        json.loads(path.read_text())


def test_a_failing_capture_leaves_a_note_and_the_others_still_run(tmp_path):
    prom = FakeProm(failing={"probe_success", "targets"})
    result = capture_prometheus(tmp_path, query=prom.query, alerts=prom.alerts, targets=prom.targets)
    assert result["probe_success.json"].startswith("failed")
    note = (tmp_path / "probe_success.json").read_text()
    assert note.startswith("[could not capture:") and "boom" in note
    assert (tmp_path / "collector-targets.json").read_text().startswith("[could not capture:")
    assert json.loads((tmp_path / "ALERTS.json").read_text())
    assert json.loads((tmp_path / "up_blackbox.json").read_text())


def test_an_unwritable_directory_does_not_raise(tmp_path):
    blocker = tmp_path / "file"
    blocker.write_text("x")
    assert capture_prometheus(blocker / "sub", query=FakeProm().query, alerts=FakeProm().alerts) is not None


def test_a_failing_stage_keeps_evidence_and_still_raises_the_original_error():
    from tests.e2e.support.elastic import Stages

    class Ev:
        data = {}

    logged, kept = [], []

    def keep(name):
        kept.append(name)
        raise RuntimeError("prometheus down")

    stage = Stages(logged.append, Ev(), on_failure=keep)
    with pytest.raises(ValueError, match="original"):
        with stage("a stage"):
            raise ValueError("original")
    assert kept == ["a stage"] and any("evidence capture for a stage failed" in line for line in logged)


def test_a_series_that_goes_stale_target_by_target_is_waited_for_until_none_is_left():
    # Run 1 on the clean branch: one of a worker's two targets was already stale, the other still read 1.
    clock, readings = Clock(), iter([[{"v": 1}, {"v": 1}], [{"v": 1}], [{"v": 1}], []])
    wait_for_absence(lambda expr: next(readings), "up == 1", what="no target is up", timeout=60, interval=5,
                     clock=clock, sleep=clock.sleep)
    assert clock.now == 15


def test_a_series_that_never_goes_away_fails_with_what_was_last_seen():
    clock = Clock()
    with pytest.raises(AssertionError) as raised:
        wait_for_absence(lambda expr: [{"v": 1}], "probe_success", what="the series is gone", timeout=20, interval=5,
                         context={"up": lambda: "[1]"}, clock=clock, sleep=clock.sleep)
    assert "the series is gone" in str(raised.value) and "after 20s" in str(raised.value) and "up=[1]" in str(raised.value)


def test_a_query_that_raises_is_not_taken_for_absence():
    clock, calls = Clock(), []

    def query(expr):
        calls.append(expr)
        if len(calls) < 3:
            raise OSError("prometheus restarting")
        return []

    wait_for_absence(query, "probe_success", what="gone", timeout=60, interval=5, clock=clock, sleep=clock.sleep)
    assert len(calls) == 3 and clock.now == 10
