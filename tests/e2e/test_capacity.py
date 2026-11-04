"""Fixed-cohort real-provider samples; serial and explicit, never a production SLO."""
from __future__ import annotations

import json
import os
from pathlib import Path
import time
import urllib.request

import pytest

from tests.e2e.harness.auth import AdminSession
from tests.e2e.harness.campaign import CampaignFixture, CompetitionFlow, Team
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack

ROOT = Path(__file__).resolve().parents[2]
pytestmark = pytest.mark.skipif(os.environ.get('E2E_CAPACITY') != '1', reason='explicit isolated capacity suite')


def collect_ready(rows, samples, elapsed, expected):
    active = [row for row in rows if row.get('active')]
    assert len(active) <= expected, 'unexpected capacity cohort'
    assert not any(row.get('outcome') == 'failed' for row in active), 'capacity assignment failed'
    for row in active:
        if row.get('outcome') == 'ready':
            samples.setdefault(row['assignment_id'], elapsed)
    return len(active) == expected and len(samples) == expected


def sample_summary(samples, *, teams, workers, cleanup_seconds):
    assert len(samples) == teams, 'incomplete capacity cohort'
    values = sorted(samples.values())
    return dict(teams=teams, workers=workers, ready_seconds=values,
                max_ready_seconds=max(values), cleanup_seconds=cleanup_seconds,
                polling_interval_seconds=0.5, sample_count=1,
                scenario='test-L1-struts2-rce', workload='open fixed cohort then archive')


def runtime_metrics(stack):
    address = stack.service_ip('resource-exporter')
    with urllib.request.urlopen(f'http://{address}:39892/runtime-metrics', timeout=10) as response:
        data = response.read(1024 * 1024).decode()
    assert 'cyberfield_runtime_' in data, 'journal metrics missing'
    return data


def finish_sample(stack, flow):
    # Do not discard the journal if host resources still need recovery. Stop the
    # whole sample series rather than launching another stack on the same host.
    clean = flow is None or flow.campaign_id is None
    if not clean:
        try:
            flow.best_effort_cleanup()
            clean = CleanupAssertions.for_stack(stack).verify(flow.campaign_id).clean
        except Exception:
            clean = False
    try:
        stack.capture_diagnostics()
    finally:
        if clean:
            stack.stop()
        else:
            pytest.exit(f'unconfirmed resource cleanup: retained {stack.project} with its journal; recover before another E2E run', returncode=1)


@pytest.mark.parametrize('workers', [1, 2, 4])
def test_fixed_cohort_capacity(workers, tmp_path):
    teams = int(os.environ.get('E2E_CAPACITY_TEAMS', '4'))
    assert 2 <= teams <= 50, 'capacity team count must be 2..50'
    stack = Stack.create(tmp_path / f'workers-{workers}')
    stack.reconcile_workers = workers
    flow = None
    try:
        endpoints = stack.start()
        admin = AdminSession().login(endpoints)
        fixture = CampaignFixture('e2e-capacity', 'Isolated runtime capacity sample',
                                  [Team(f'team-{i}', f'Team {i}') for i in range(teams)],
                                  ['test-L1-struts2-rce'])
        flow = CompetitionFlow(admin, Report(), fixture, scenario_root=ROOT / 'campaigns/scenarios', absence_probe=CleanupAssertions.for_stack(stack).verify)
        flow.prepare()
        start = time.monotonic()
        flow.open()
        samples = {}
        snapshots = []
        while True:
            rows = admin.get(f'/v1/campaigns/{flow.campaign_id}/assignments')['assignments']
            elapsed = time.monotonic() - start
            if collect_ready(rows, samples, elapsed, teams):
                break
            assert elapsed < 600, 'capacity cohort did not become ready'
            # Bounded samples prove the real scrape is available under load.
            if len(snapshots) < 3:
                snapshots.append((time.monotonic() - start, runtime_metrics(stack)))
            time.sleep(0.5)
        flow.wait_ready()
        cleanup_start = time.monotonic()
        flow.archive()
        flow.wait_cleanup()
        cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
        assert cleanup.clean, cleanup.residual()
        summary = sample_summary(samples, teams=teams, workers=workers,
                                 cleanup_seconds=time.monotonic() - cleanup_start)
        summary['sysbox_image'] = os.environ['SYSBOX_IMAGE']
        snapshots.append((time.monotonic() - start, runtime_metrics(stack)))
        summary['metric_samples'] = []
        for index, (elapsed, metrics) in enumerate(snapshots):
            filename = f'runtime-metrics-{index}.prom'
            (stack.artifact_dir / filename).write_text(metrics)
            summary['metric_samples'].append(dict(elapsed_seconds=elapsed, file=filename))
        (stack.artifact_dir / 'capacity.json').write_text(json.dumps(summary, indent=2))
    finally:
        finish_sample(stack, flow)
