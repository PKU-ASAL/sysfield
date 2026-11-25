"""Reading Prometheus series in a real-stack run: a bounded retry, and the evidence kept when a stage fails.

Both are pure given a query function, so they are unit-tested with a fake (tests/e2e/unit/test_prom_evidence.py).
"""
from __future__ import annotations

import json
import time
from pathlib import Path
from typing import Callable

from tests.e2e.harness.wait import wait_until

# (file name, PromQL) of every instant series kept; alerts and the collector's target list are added on top.
CAPTURES = (
    ("probe_success.json", "probe_success"),
    ("up_blackbox.json", 'up{job="blackbox"}'),
    ("ALERTS_series.json", "ALERTS"),
    ("sla_collector.json", '{__name__=~"sla_collector_.*"}'),
)


def wait_for_series(query: Callable[[str], list], expr: str, *, what: str, timeout: float = 60.0, interval: float = 5.0,
                    context: dict[str, Callable[[], object]] | None = None, clock=time.monotonic, sleep=time.sleep) -> list:
    """Retry an instant query until it returns something, for at most ``timeout`` seconds (not longer: a series that
    is stale for a minute is a finding, not noise). A query that raises counts as "nothing yet". On timeout the
    error names the last reading of every ``context`` series, so the failure carries what Prometheus showed."""
    def read():
        return query(expr) or None
    try:
        return wait_until(what, read, timeout=timeout, interval=interval, retry_errors=(Exception,), clock=clock, sleep=sleep)
    except AssertionError as error:
        seen = []
        for name, producer in (context or {}).items():
            try:
                seen.append(f"{name}={producer()}")
            except Exception as failure:  # noqa: BLE001 - evidence in an error message
                seen.append(f"{name}=[unreadable: {type(failure).__name__}]")
        raise AssertionError(f"{error} after {timeout:.0f}s{(': ' + ' '.join(seen)) if seen else ''}") from None


def wait_for_absence(query: Callable[[str], list], expr: str, *, what: str, timeout: float = 60.0, interval: float = 5.0,
                     context: dict[str, Callable[[], object]] | None = None, clock=time.monotonic, sleep=time.sleep) -> None:
    """The opposite of ``wait_for_series``: retry until the query returns nothing. A series that stops being scraped
    is marked stale only at the next scrape of that target, and a worker with several targets goes stale target by
    target, so "gone" is also a steady-state claim. A query that raises is not "gone"; it is retried."""
    def gone():
        return True if not query(expr) else None
    try:
        wait_until(what, gone, timeout=timeout, interval=interval, retry_errors=(Exception,), clock=clock, sleep=sleep)
    except AssertionError as error:
        seen = []
        for name, producer in (context or {}).items():
            try:
                seen.append(f"{name}={producer()}")
            except Exception as failure:  # noqa: BLE001 - evidence in an error message
                seen.append(f"{name}=[unreadable: {type(failure).__name__}]")
        raise AssertionError(f"{error} after {timeout:.0f}s{(': ' + ' '.join(seen)) if seen else ''}") from None


def capture_prometheus(directory: Path, *, query: Callable[[str], list], alerts: Callable[[], list],
                       targets: Callable[[], str] | None = None) -> dict[str, str]:
    """Write each series as JSON under ``directory``. Every capture is independent; one that fails writes
    ``[could not capture: ...]`` instead of an empty file. Never raises. Returns file -> "ok" | "failed: ...".
    """
    outcome: dict[str, str] = {}
    try:
        Path(directory).mkdir(parents=True, exist_ok=True)
    except OSError as error:
        return {"directory": f"failed: {error}"}

    def keep(name: str, producer: Callable[[], object]) -> None:
        try:
            value = producer()
            text = value if isinstance(value, str) else json.dumps(value, indent=2, sort_keys=True)
            outcome[name] = "ok"
        except Exception as error:  # noqa: BLE001
            text = f"[could not capture: {type(error).__name__}: {error}]"
            outcome[name] = f"failed: {type(error).__name__}: {error}"
        try:
            (Path(directory) / name).write_text(text if text.strip() else "[captured, but empty]")
        except OSError:
            outcome[name] = "failed: not written"

    for name, expr in CAPTURES:
        keep(name, lambda expr=expr: query(expr))
    keep("ALERTS.json", alerts)
    if targets is not None:
        keep("collector-targets.json", targets)
    return outcome
