"""Fixture and bookkeeping for the elastic-competition E2E (docs/ongoing/e2e-elastic-competition.md)."""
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


@pytest.fixture(scope="module")
def elastic_platform(tmp_path_factory):
    lab_file = os.environ.get("E2E_WORKER_LAB")
    if not lab_file:
        raise RuntimeError("the elastic E2E requires E2E_WORKER_LAB; see tests/e2e/env/worker-lab-elastic.example.json")
    if _model_env() is None:
        pytest.skip("no model gateway configured (DEEPSEEK_API_KEY/LLM_API_KEY)")
    config = LabConfig.load(Path(lab_file))
    if len(config.deferred) != 1 or len(config.workers) != 3:
        raise RuntimeError("the elastic lab needs three workers, one of them deferred")
    with WorkerLab(config) as lab:
        # No count limit (capacity 0): what a worker can take is what its own Sysbox says it has left. The fixture puts the
        # heavy scenario first, so two workers hold two teams' first environments and the third team has to wait.
        stack = ElasticStack(lab, tmp_path_factory.mktemp("e2e-elastic"), worker_capacity=int(os.environ.get("E2E_WORKER_CAPACITY", "0")))
        evidence = Evidence(lab.run_id)
        stack.stack._ensure_dsh_network()
        try:
            stack.start()
            stack.start_audit_proxy()
            yield stack, stack.endpoints(), evidence
        finally:
            evidence.write(lab.run_dir / "elastic-evidence.json")
            stack.capture_diagnostics()
            stack.stop()
            stack.stack._remove_dsh_network()


@pytest.fixture(scope="module")
def failover_platform(tmp_path_factory):
    """Like ``elastic_platform`` but for the suite that needs no model: no audit proxy, room for two environments
    on each worker, and the third worker waits until the test boots it."""
    lab_file = os.environ.get("E2E_WORKER_LAB")
    if not lab_file:
        raise RuntimeError("the failover E2E requires E2E_WORKER_LAB; see tests/e2e/env/worker-lab-elastic.example.json")
    config = LabConfig.load(Path(lab_file))
    if len(config.deferred) != 1 or len(config.workers) != 3:
        raise RuntimeError("the failover lab needs three workers, one of them deferred")
    with WorkerLab(config) as lab:
        stack = ElasticStack(lab, tmp_path_factory.mktemp("e2e-failover"),
                             worker_capacity=int(os.environ.get("E2E_WORKER_CAPACITY", "2")), audit=False)
        evidence = Evidence(lab.run_id)
        try:
            stack.start()
            yield stack, stack.endpoints(), evidence
        finally:
            evidence.write(lab.run_dir / "failover-evidence.json")
            stack.capture_diagnostics()
            stack.stop()


class Stages:
    """Numbered stage banners with their duration, so a long run can be followed and a failure placed."""

    def __init__(self, log, evidence):
        self.log, self.evidence, self.durations = log, evidence, {}

    @contextmanager
    def __call__(self, name: str):
        self.log(f"=== stage: {name}")
        started = time.monotonic()
        try:
            yield
        except BaseException:
            self.log(f"=== stage FAILED: {name} after {time.monotonic() - started:.0f}s")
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
