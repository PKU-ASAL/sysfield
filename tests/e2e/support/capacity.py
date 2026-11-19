"""Shared capacity-sample helpers."""
from __future__ import annotations


def collect_ready(rows, samples, elapsed, expected):
    active = [row for row in rows if row.get("active")]
    assert len(active) <= expected, "unexpected capacity cohort"
    assert not any(row.get("outcome") == "failed" for row in active), "capacity assignment failed"
    for row in active:
        if row.get("outcome") == "ready":
            samples.setdefault(row["assignment_id"], elapsed)
    return len(active) == expected and len(samples) == expected


def sample_summary(samples, *, teams, workers, cleanup_seconds):
    assert len(samples) == teams, "incomplete capacity cohort"
    values = sorted(samples.values())
    return dict(teams=teams, workers=workers, ready_seconds=values,
                max_ready_seconds=max(values), cleanup_seconds=cleanup_seconds,
                polling_interval_seconds=0.5, sample_count=1,
                scenario="test-L1-struts2-rce", workload="open fixed cohort then archive")
