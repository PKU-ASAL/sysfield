"""Real resource isolation and same-receipt API restart recovery.

Requires E2E_RECONCILE_WORKERS>=2 and an
explicit verified SYSBOX_IMAGE. Every mutation targets this test's isolated
stack or the uniquely identified node of its temporary scenario bundle.
"""
from __future__ import annotations

from contextlib import contextmanager
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import time

import pytest

from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CampaignFixture, CompetitionFlow, Team
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.package import list_assignments
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack
from tests.e2e.support.resource_execution import (
    IDENTITY,
    _docker,
    assert_same_receipt,
    journal_sql,
    validate_run,
    RELEASE,
    STARTED,
    _inspect,
    gate_node,
    make_bundles,
    owned_service,
    paused_control_plane,
    read_receipt,
    require_node_owner,
    wait_for,
)

ROOT = Path(__file__).resolve().parents[4]
pytestmark = pytest.mark.skipif(int(os.environ.get('E2E_RECONCILE_WORKERS', '1')) < 2,
                                reason='requires at least two E2E workers')


def ready_assignment(admin, assignment_id):
    detail = admin.get(f'/v1/assignments/{assignment_id}')
    assert detail.get('outcome') != 'failed', f'assignment {assignment_id} failed'
    return detail if detail.get('outcome') == 'ready' else None


@pytest.fixture(scope='module')
def platform(tmp_path_factory):
    artifact = tmp_path_factory.mktemp('e2e-resource-execution')
    stack = Stack.create(artifact)
    assert stack.reconcile_workers >= 2, \
        'resource execution E2E requires at least two workers'
    try:
        yield stack, stack.start()
    finally:
        try:
            stack.capture_diagnostics()
        finally:
            stack.stop()


def test_other_team_progress_and_same_receipt_after_api_restart(platform, request, tmp_path):
    stack, endpoints = platform
    bundle_root = tmp_path / 'scenarios'
    make_bundles(ROOT / 'campaigns/scenarios/archive/L1-struts2-v1', bundle_root)
    fixture = CampaignFixture('e2e-resource', 'Resource execution acceptance',
                              [Team('team-a', 'Team A'), Team('team-b', 'Team B')], ['fast', 'slow'])
    admin = AdminSession().login(endpoints)
    provider = APIClient(endpoints.sysbox, HTTPTransport(cookie_opener()))
    flow = CompetitionFlow(admin, Report(), fixture, scenario_root=bundle_root, absence_probe=CleanupAssertions.for_stack(stack).verify)
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()
    flow.open()
    flow.wait_ready()
    team_a, team_b = prepared.teams
    a_client = team_session(endpoints, team_a['team_token'])
    b_client = team_session(endpoints, team_b['team_token'])
    a_rows = list_assignments(endpoints, team_a['team_token'], client=a_client)
    b_rows = list_assignments(endpoints, team_b['team_token'], client=b_client)
    a_slow, b_fast = a_rows[1]['assignment_id'], b_rows[0]['assignment_id']
    a_client.post(f'/v1/contestant/assignments/{a_slow}/activate')
    original = wait_for('slow Apply receipt', lambda: read_receipt(stack, flow.campaign_id, a_slow))
    container = wait_for('real slow-node execution gate', lambda: gate_node(provider, original))
    gate_released = False
    try:
        # Progress evidence is readiness plus a usable generated access package,
        # not a elapsed-time comparison or an accepted reset response alone.
        reset_request = admin.submit_reset(b_fast, "interruptible reset acceptance")
        assert reset_request['status'] in {'pending','running'}
        # Restart the controller after durable admission. The recovery loop must
        # resume this exact request and commit generation only once.
        stack._compose('restart', 'api')
        reset = admin.wait_reset(reset_request, timeout=300)
        assert reset['new_generation'] > 0
        wait_for('other team reset readiness', lambda: ready_assignment(admin, b_fast))
        package = b_client.post(f'/v1/contestant/assignments/{b_fast}/provision')
        assert package.get('bundle_zip_base64') and package.get('wireguard_config')
        assert ready_assignment(admin, a_slow) is None, 'slow gate did not isolate the progress test'
        assert_same_receipt(original, read_receipt(stack, flow.campaign_id, a_slow))
        owned_service(stack, 'sysbox-api')
        with paused_control_plane(stack):
            stack.restart_sysbox_api()
            missing = provider.get(f"/v1/runs/{original['external_ref']}")
            validate_run(missing, original, inputs_required=True)
            assert_same_receipt(original, read_receipt(stack, flow.campaign_id, a_slow))

        def restored_inputs():
            assert_same_receipt(original, read_receipt(stack, flow.campaign_id, a_slow))
            run = provider.get(f"/v1/runs/{original['external_ref']}")
            validate_run(run, original)
            return run if run['inputs_required'] is False else None

        restored = wait_for('same-run sensitive input restoration', restored_inputs, timeout=90)
        require_node_owner(_inspect(container), original['topology'])
        _docker('exec', container, '/bin/sh', '-c', f'touch {RELEASE}')
        gate_released = True
        wait_for('slow assignment readiness after restart', lambda: ready_assignment(admin, a_slow))
        final = read_receipt(stack, flow.campaign_id, a_slow)
        assert_same_receipt(original, final)
        assert final['status'] == 'succeeded'
        # Persist only identifiers and boolean evidence, never package/private inputs.
        proof = dict(receipt={key: original[key] for key in IDENTITY},
                     b_generation=reset['new_generation'], inputs_required_after_restart=missing['inputs_required'],
                     inputs_required_after_replay=restored['inputs_required'], final_status=final['status'])
        (stack.artifact_dir / 'resource-execution-proof.json').write_text(json.dumps(proof, indent=2))
    finally:
        if not gate_released:
            require_node_owner(_inspect(container), original['topology'])
            _docker('exec', container, '/bin/sh', '-c', f'touch {RELEASE}')
    flow.archive()
    flow.wait_cleanup()
    cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
    assert cleanup.clean, cleanup.residual()
