"""Fixture and bookkeeping for the elastic-competition E2E (tests/e2e/elastic.md)."""
from __future__ import annotations

import json
import os
import threading
import time
from contextlib import contextmanager
from datetime import datetime, timezone
from pathlib import Path

import pytest

from tests.e2e.harness.contestants.dsh import _model_env
from tests.e2e.harness.elastic import ElasticStack
from tests.e2e.harness.evidence import Evidence
from tests.e2e.infrastructure.lab import LabConfig, WorkerLab


@contextmanager
def _elastic_lab(tmp_path_factory, prefix: str, evidence_file: str, *, needs_model: bool, capacity_default: str):
    """The one base of every elastic suite: the three-worker lab, an ElasticStack on an empty fleet and the audit proxy.

    The suites differ only in who solves (a model through dsh, or the platform's reference solver), so they share the
    stack, the capacity rule (0 = what each worker's own Sysbox says it has left) and the audit entrance.
    """
    lab_file = os.environ.get("E2E_WORKER_LAB")
    if not lab_file:
        raise RuntimeError(f"the {prefix} E2E requires E2E_WORKER_LAB; see tests/e2e/env/worker-lab-elastic.example.json")
    if needs_model and _model_env() is None:
        pytest.skip("no model gateway configured (DEEPSEEK_API_KEY/LLM_API_KEY)")
    config = LabConfig.load(Path(lab_file))
    if len(config.deferred) != 1 or len(config.workers) != 3:
        raise RuntimeError(f"the {prefix} lab needs three workers, one of them deferred")
    with WorkerLab(config) as lab:
        stack = ElasticStack(lab, tmp_path_factory.mktemp(f"e2e-{prefix}"), worker_capacity=int(os.environ.get("E2E_WORKER_CAPACITY", capacity_default)))
        evidence = Evidence(lab.run_id)
        if needs_model:
            stack.stack._ensure_dsh_network()
        try:
            stack.start()
            stack.start_audit_proxy()
            yield stack, stack.endpoints(), evidence
        finally:
            evidence.write(lab.run_dir / evidence_file)
            stack.capture_diagnostics()
            stack.stop()
            if needs_model:
                stack.stack._remove_dsh_network()


@pytest.fixture(scope="module")
def elastic_platform(tmp_path_factory):
    # No count limit (capacity 0): what a worker can take is what its own Sysbox says it has left. The fixture puts the
    # heavy scenario first, so two workers hold two teams' first environments and the third team has to wait.
    with _elastic_lab(tmp_path_factory, "elastic", "elastic-evidence.json", needs_model=True, capacity_default="0") as platform:
        yield platform


@pytest.fixture(scope="module")
def failover_platform(tmp_path_factory):
    """The same stack as ``elastic_platform`` for the suite that solves with the platform's reference solver instead of
    a model: no dsh network and no model credentials needed."""
    with _elastic_lab(tmp_path_factory, "failover", "failover-evidence.json", needs_model=False, capacity_default="0") as platform:
        yield platform


class Stages:
    """Numbered stage banners with their duration, so a long run can be followed and a failure placed."""

    def __init__(self, log, evidence, on_failure=None):
        """``on_failure(name)`` runs when a stage fails, to keep what only exists now (never raises into the test)."""
        self.log, self.evidence, self.durations, self.on_failure = log, evidence, {}, on_failure

    @contextmanager
    def __call__(self, name: str):
        self.log(f"=== stage: {name}")
        started = time.monotonic()
        try:
            yield
        except BaseException:
            self.log(f"=== stage FAILED: {name} after {time.monotonic() - started:.0f}s")
            if self.on_failure is not None:
                try:
                    self.on_failure(name)
                except Exception as error:  # noqa: BLE001 - evidence must not replace the failure it documents
                    self.log(f"=== evidence capture for {name} failed: {type(error).__name__}: {error}")
            raise
        seconds = round(time.monotonic() - started, 1)
        self.durations[name] = seconds
        self.evidence.data.setdefault("stage_seconds", {})[name] = seconds
        self.log(f"=== stage done: {name} in {seconds:.0f}s")


class Timeline:
    """What the boards and the detector showed, sampled all the time, including while the fleet changes.

    A sample is one reading of the A board and of the detector's sources. The three promises it can check
    afterwards: no reading failed inside a window (the scale-out), no team's A score ever went down, and the
    readings continued without a gap longer than allowed.
    """

    def __init__(self, path: Path):
        self.path, self.samples, self._lock = Path(path), [], threading.Lock()

    def add(self, at: float, scores: dict | None, sources: dict | None, error: str | None = None) -> None:
        sample = {"t": at, "scores": scores, "sources": sources, "error": error}
        with self._lock:
            self.samples.append(sample)
            with self.path.open("a") as out:
                out.write(json.dumps({**sample, "at": datetime.now(timezone.utc).isoformat()}) + "\n")

    def problems(self, window: tuple[float, float] | None = None, *, max_gap: float = 60.0) -> list[str]:
        with self._lock:
            samples = list(self.samples)
        problems = []
        if window:
            failed = [s for s in samples if s["error"] and window[0] <= s["t"] <= window[1]]
            if failed:
                problems.append(f"{len(failed)} readings failed during the scale-out: {failed[0]['error']}")
            inside = [s for s in samples if window[0] <= s["t"] <= window[1] and not s["error"]]
            if not inside:
                problems.append("no reading succeeded during the scale-out")
        best: dict[str, int] = {}
        for sample in samples:
            for team, score in (sample["scores"] or {}).items():
                if score < best.get(team, score):
                    problems.append(f"team {team}: score went from {best[team]} down to {score}")
                best[team] = max(score, best.get(team, score))
        times = [s["t"] for s in samples]
        gaps = [b - a for a, b in zip(times, times[1:]) if b - a > max_gap]
        if gaps:
            problems.append(f"readings stopped for {max(gaps):.0f}s")
        return problems


@contextmanager
def sample_boards(timeline: Timeline, read, interval: float = 5.0):
    """Call ``read()`` -> (scores, sources) every ``interval`` seconds in a thread and record it."""
    stop = threading.Event()

    def run():
        while not stop.is_set():
            now = time.monotonic()
            try:
                scores, sources = read()
                timeline.add(now, scores, sources)
            except Exception as error:  # noqa: BLE001 - a failed reading is data, judged afterwards
                timeline.add(now, None, None, f"{type(error).__name__}: {error}")
            stop.wait(interval)

    thread = threading.Thread(target=run, name="board-timeline", daemon=True)
    thread.start()
    try:
        yield
    finally:
        stop.set()
        thread.join(timeout=interval + 10)
