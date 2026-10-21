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

ROOT = Path(__file__).resolve().parents[2]
STARTED = '/tmp/cyberfield-resource-test-started'
RELEASE = '/tmp/cyberfield-resource-test-release'
IDENTITY = ('id', 'operation_key', 'external_ref', 'topology', 'generation',
            'intent_revision', 'input_digest', 'apply_deadline')
pytestmark = pytest.mark.skipif(int(os.environ.get('E2E_RECONCILE_WORKERS', '1')) < 2,
                                reason='requires at least two E2E workers')


def make_bundles(source: Path, target: Path) -> None:
    """Copy fixtures, never change the repository's existing scenario bundles."""
    for name in ('fast', 'slow'):
        shutil.copytree(source, target / name)
    command = (f'touch {STARTED}; for i in $(seq 1 180); do '
               f'[ -f {RELEASE} ] && exit 0; sleep 1; done; exit 1')
    extra = ('\ncheck "resource_execution_gate" {\n'
             '  data "sysbox_exec" "gate" {\n'
             '    node = sysbox_node.web.id\n'
             '    timeout = 200\n'
             f'    argv = ["/bin/sh", "-c", {json.dumps(command)}]\n'
             '  }\n'
             '  assert {\n'
             '    condition = data.sysbox_exec.gate.exit_code == 0\n'
             '    error_message = "test-owned resource gate was not released"\n'
             '  }\n}\n')
    hcl = target / 'slow' / 'sysbox' / 'field.sysbox.hcl'
    hcl.write_text(hcl.read_text() + extra)


def wait_for(description, check, *, timeout=240, clock=time.monotonic, sleep=time.sleep):
    deadline = clock() + timeout
    while True:
        result = check()
        if result is not None:
            return result
        if clock() >= deadline:
            raise AssertionError(f'timed out waiting for {description}')
        sleep(0.5)


def _docker(*args, check=True):
    return subprocess.run(['docker', *args], text=True, capture_output=True,
                          check=check, timeout=20)


def _inspect(container):
    # No shell interpolation, and no option-like resource identifiers.
    if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]*', container):
        raise AssertionError('invalid container identity')
    rows = json.loads(_docker('inspect', '--type', 'container', container).stdout)
    assert len(rows) == 1, 'container identity is ambiguous'
    return rows[0]


def require_service_owner(details, stack, service):
    labels = details.get('Config', {}).get('Labels') or {}
    assert labels.get('com.docker.compose.project') == stack.project, 'service ownership mismatch'
    assert labels.get('com.docker.compose.service') == service, 'service ownership mismatch'


def require_node_owner(details, topology):
    labels = details.get('Config', {}).get('Labels') or {}
    assert labels.get('sysbox.topology') == topology, 'node ownership mismatch'


def owned_service(stack, service):
    assert re.fullmatch(r'cyberfield-e2e-[0-9a-f]{10}', stack.project), 'not an isolated E2E stack'
    assert service in {'postgres', 'cyberfieldd', 'sysbox-api'}
    ids = stack._compose('ps', '-q', service, capture_output=True).stdout.split()
    assert len(ids) == 1, f'{service} identity is ambiguous'
    require_service_owner(_inspect(ids[0]), stack, service)
    return ids[0]


@contextmanager
def paused_control_plane(stack):
    owner = owned_service(stack, 'cyberfieldd')
    stack._compose('pause', 'cyberfieldd')
    try:
        yield
    finally:
        assert owned_service(stack, 'cyberfieldd') == owner, 'paused service identity changed'
        stack._compose('unpause', 'cyberfieldd')


def journal_sql(campaign_id, assignment_id):
    for value in (campaign_id, assignment_id):
        if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.:-]*', value):
            raise ValueError('invalid test-owned journal identity')
    return ("SELECT COALESCE(json_agg(row_to_json(receipt)), '[]'::json) FROM ("
            "SELECT o.id,o.operation_key,o.external_ref,o.topology,o.generation,"
            "o.intent_revision,o.input_digest,o.apply_deadline,o.status "
            "FROM assignment_runtime_operations o JOIN assignments a ON a.id=o.assignment_id "
            f"WHERE a.campaign_id='{campaign_id}' AND o.assignment_id='{assignment_id}' "
            "AND o.intent='apply' ORDER BY o.created_at) receipt")


def read_receipt(stack, campaign_id, assignment_id):
    sql = journal_sql(campaign_id, assignment_id)
    result = _docker('exec', owned_service(stack, 'postgres'), 'psql', '-X', '-v',
                     'ON_ERROR_STOP=1', '-U', 'cyberfield', '-d', 'cyberfield', '-tAc', sql)
    rows = json.loads(result.stdout)
    assert len(rows) <= 1, 'slow assignment received replacement Apply intents'
    if not rows or not rows[0].get('external_ref'):
        return None
    return rows[0]


def assert_same_receipt(expected, actual):
    assert actual is not None, 'accepted Apply receipt disappeared'
    assert all(actual.get(key) == expected.get(key) for key in IDENTITY), 'Apply receipt identity changed'


def validate_run(payload, receipt, *, inputs_required=None):
    assert payload.get('id') == receipt['external_ref'], 'Sysbox run identity changed'
    assert payload.get('operation_key') == receipt['operation_key'], 'Sysbox key identity changed'
    assert payload.get('topology') == receipt['topology'], 'Sysbox topology identity changed'
    assert payload.get('op') == 'apply', 'Sysbox operation kind changed'
    assert payload.get('status') in {'queued', 'assigned', 'running'}, 'gate operation unexpectedly terminal'
    assert isinstance(payload.get('inputs_required'), bool), 'missing rehydration state'
    if inputs_required is not None:
        assert payload['inputs_required'] is inputs_required, 'unexpected rehydration state'


def gate_node(provider, receipt):
    inventory = provider.get(f"/v1/topologies/{receipt['topology']}/resources")
    resources = inventory['resources']
    nodes = [row for row in resources if row.get('type') in {'node', 'sysbox_node'}
             and (row.get('name') == 'web' or row.get('resource') == 'sysbox_node.web')]
    if not nodes or not (nodes[0].get('observation') or {}).get('external_id'):
        return None
    assert len(nodes) == 1, 'slow scenario node identity is ambiguous'
    container = nodes[0]['observation']['external_id']
    details = _inspect(container)
    require_node_owner(details, receipt['topology'])
    result = _docker('exec', details['Id'], '/bin/sh', '-c', f'test -f {STARTED}', check=False)
    if result.returncode == 1:
        return None
    assert result.returncode == 0, 'cannot inspect test gate state'
    return details['Id']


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
    make_bundles(ROOT / 'campaigns/scenarios/test-L1-struts2-rce', bundle_root)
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
        stack._compose('restart', 'cyberfieldd')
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
