"""Real prerequisite and live-release acceptance; isolated host only.

Only OAuth's upstream is mocked by the shared harness. Flags are read through
real WireGuard/S2-045 and submitted to the real API, never inserted in SQL.
"""
from dataclasses import replace
from pathlib import Path
import shutil
import uuid

import pytest
import yaml

from tests.e2e.harness.api import APIError
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.contestants.reference import ReferenceContestant, ConnectedAccess, derive_target
from tests.e2e.harness.package import prepare_package
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack
from tests.e2e.harness.wait import wait_until
from tests.e2e.test_admin_environment_control import containers

ROOT = Path(__file__).resolve().parents[2]


def variants(root):
    names = ['release-a', 'release-b', 'release-c']
    for name in names:
        target = root / name
        shutil.copytree(ROOT / 'campaigns/scenarios/test-L1-struts2-rce', target)
        metadata = target / 'metadata.yaml'
        data = yaml.safe_load(metadata.read_text())
        data['name'] = name
        metadata.write_text(yaml.safe_dump(data, allow_unicode=True))
    a = root / names[0]
    canary = a / 'canary.yaml'
    data = yaml.safe_load(canary.read_text())
    data['canary']['flags'].append({'name': 'extra', 'node': 'web', 'value': 0})
    canary.write_text(yaml.safe_dump(data))
    script = a / 'sysbox/files/web/flaglization.sh'
    script.write_text(script.read_text() + '\nprintf "%s\\n" "$EXTRA_FLAG" > /zero-flag\n')
    hcl = a / 'sysbox/field.sysbox.hcl'
    hcl.write_text(hcl.read_text().replace('FLAG = "secret://input/flag"', 'FLAG = "secret://input/flag"\n      EXTRA_FLAG = "secret://input/extra"'))
    return names


def test_prerequisites_and_live_release(tmp_path):
    stack = Stack.create(tmp_path / 'stack')
    assert stack.reconcile_workers >= 2
    flow = None
    try:
        endpoints = stack.start()
        admin = AdminSession().login(endpoints)
        source = tmp_path / 'scenarios'
        names = variants(source)
        fixture = replace(load_fixture(ROOT / 'tests/e2e/fixtures/campaign.yaml'),
                          campaign_id='e2e-release', scenarios=names)
        flow = CompetitionFlow(admin, Report(), fixture, scenario_root=source,
                               absence_probe=CleanupAssertions.for_stack(stack).verify)
        prepared = flow.prepare()
        cid = flow.campaign_id
        revisions = [prepared.revision_ids[n] for n in names]
        detail = lambda: admin.get(f'/v1/campaigns/{cid}')

        def request(mode, selected=None):
            return {'expected_version': detail()['version'],
                    'idempotency_key': str(uuid.uuid4()), 'reason': 'isolated release acceptance',
                    'revision_ids': selected or revisions, 'mode': mode}

        def change(mode, selected=None):
            body = request(mode, selected)
            result = admin.post(f'/v1/campaigns/{cid}/scenario-release', body)
            assert result['accepted']
            assert admin.post(f'/v1/campaigns/{cid}/scenario-release', body) == result
            return body, result

        rules = [{'revision_id': rev, 'release': {
            'mode': 'force_closed', 'prerequisite_revision_ids': revisions[:2] if i == 2 else []}}
            for i, rev in enumerate(revisions)]
        admin.request('PUT', f'/v1/campaigns/{cid}/scenario-release-rules', {
            'expected_version': detail()['version'], 'idempotency_key': str(uuid.uuid4()),
            'reason': 'A and B before C, including zero-point objective', 'scenarios': rules})
        flow.open()  # All-locked first login must succeed without creating resources.

        def login(team):
            token = admin.post(f"/v1/campaigns/{cid}/teams/{team['team_id']}/join-token")['token']
            return team_session(endpoints, token), token

        red, token = login(prepared.teams[0])
        other, _ = login(prepared.teams[1])
        rows = lambda client: client.get('/v1/contestant/me')['assignments']
        by_revision = lambda client: {r['scenario_revision_id']: r for r in rows(client)}
        assert len(rows(red)) == 3
        assert all(not r['active'] and not r['release']['available'] for r in rows(red))
        assert all(not containers(r['topology_name']) for r in admin.get(f'/v1/campaigns/{cid}/assignments')['assignments'])
        with pytest.raises(APIError) as forbidden:
            red.post(f'/v1/campaigns/{cid}/scenario-release', request('force_open'))
        assert forbidden.value.status == 403
        change('auto')
        a, b, c = (by_revision(red)[rev]['assignment_id'] for rev in revisions)

        def locked(client, aid):
            for method, suffix in [('GET', 'scenario'), ('POST', 'activate'), ('POST', 'submit')]:
                with pytest.raises(APIError) as denied:
                    client.request(method, f'/v1/contestant/assignments/{aid}/{suffix}',
                                   {'flag': 'not-a-flag'} if suffix == 'submit' else None)
                assert denied.value.status in (403, 409)

        locked(red, c)
        probe = ReferenceContestant(wg_timeout=10, ready_timeout=300)

        def access(aid, label):
            red.post(f'/v1/contestant/assignments/{aid}/activate')
            probe._wait_ready(red, aid)
            p = prepare_package(endpoints, token, tmp_path / label, assignment_id=aid, client=red)
            return p, ConnectedAccess(aid, 'test-L1-struts2-rce', p.wg_conf, p.agent_token)

        pb, _ = access(b, 'b')
        flag_b = probe._exploit(pb.wg_conf, '/', '/flag')
        assert red.post(f'/v1/contestant/assignments/{b}/submit', {'flag': flag_b})['status'] == 'correct'
        locked(red, c)
        pa, _ = access(a, 'a')
        flag_a = probe._exploit(pa.wg_conf, '/', '/flag')
        assert red.post(f'/v1/contestant/assignments/{a}/submit', {'flag': flag_a})['status'] == 'correct'
        locked(red, c)  # Scoring all positive points is insufficient.
        zero = probe._exploit(pa.wg_conf, '/', '/zero-flag')
        result = red.post(f'/v1/contestant/assignments/{a}/submit', {'flag': zero})
        assert result['status'] == 'correct' and result['score_delta'] == 0
        assert by_revision(red)[revisions[2]]['release']['available']
        locked(other, by_revision(other)[revisions[2]]['assignment_id'])

        pc, old_access = access(c, 'c-before')
        address = derive_target(pc.wg_conf.read_text())
        assert probe.reachability(old_access, [address], timeout=3)[0]
        scoreboard = admin.get('/v1/scoreboard')
        generations = {r['assignment_id']: r['generation'] for r in rows(red)}
        body, _ = change('force_closed', [revisions[2]])
        locked(red, c)
        with pytest.raises(APIError):
            red.post_bearer(f'/v1/contestant/assignments/{c}/submit', {'flag': 'not-a-flag'}, pc.agent_token)
        conflict = {**body, 'mode': 'force_open'}
        with pytest.raises(APIError) as stale:
            admin.post(f'/v1/campaigns/{cid}/scenario-release', conflict)
        assert stale.value.status == 409
        stack._compose('restart', 'api')

        def closed():
            row = by_revision(red)[revisions[2]]
            admin_row = next(r for r in admin.get(f'/v1/campaigns/{cid}/assignments')['assignments'] if r['assignment_id'] == c)
            return (not row['release']['available'] and not row['active']
                    and not admin_row.get('suspend_pending') and not containers(admin_row['topology_name']))

        wait_until('release closure and restart recovery', closed, timeout=300)
        assert not probe.reachability(old_access, [address], timeout=3)[0]
        assert admin.get('/v1/scoreboard') == scoreboard
        assert {r['assignment_id']: r['generation'] for r in rows(red)} == generations
        change('force_open', [revisions[2]])
        assert by_revision(other)[revisions[2]]['release']['available']
        assert not by_revision(red)[revisions[2]]['active']  # Release is not activation.
        fresh, new_access = access(c, 'c-after')
        assert fresh.agent_token != pc.agent_token
        assert probe.reachability(new_access, [derive_target(fresh.wg_conf.read_text())], timeout=3)[0]
        with pytest.raises(APIError):
            red.post_bearer(f'/v1/contestant/assignments/{c}/submit', {'flag': 'not-a-flag'}, pc.agent_token)
        change('auto', [revisions[2]])
        assert by_revision(red)[revisions[2]]['release']['available']
        locked(other, by_revision(other)[revisions[2]]['assignment_id'])
        flow.best_effort_cleanup()
        assert CleanupAssertions.for_stack(stack).verify(cid).clean
    finally:
        if flow:
            flow.best_effort_cleanup()
        stack.capture_diagnostics()
        stack.stop()
