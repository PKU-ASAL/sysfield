"""Kill a leased agent process in a private daemon and verify safe expiry/cleanup."""
from __future__ import annotations
import json
import os
from pathlib import Path
import re
import subprocess
import time
from datetime import datetime
from types import SimpleNamespace

import pytest
import yaml

from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CampaignFixture, CompetitionFlow, Team
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import ROOT, Stack
from tests.e2e.support.soak import verify_proof, docker
from tests.e2e.support.resource_execution import make_bundles, read_receipt, gate_node, wait_for, paused_control_plane

pytestmark=pytest.mark.skipif(os.environ.get('E2E_SOAK')!='1',reason='private daemon only')


def owned_agent(stack):
    ids=stack._compose('ps','-q','sysbox-agent',capture_output=True).stdout.split()
    assert len(ids)==1
    value=json.loads(docker('inspect',ids[0]))[0]
    labels=value['Config']['Labels']
    assert labels.get('com.docker.compose.project')==stack.project
    assert labels.get('com.docker.compose.service')=='sysbox-agent'
    return ids[0]


def command_status(stack,run_id):
    assert re.fullmatch(r'[A-Za-z0-9_-]+',run_id)
    sql="SELECT status FROM sysbox_agent_commands WHERE data->'run'->>'id'='"+run_id+"'"
    result=stack._compose('exec','-T','sysbox-postgres','sh','-c','exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$1"','sh',sql,capture_output=True)
    rows=result.stdout.splitlines()
    return rows[0] if len(rows)==1 else None


def test_agent_kill_fences_old_run_and_releases_resources(tmp_path):
    proof=json.loads(Path(os.environ['E2E_SOAK_PROOF']).read_text())
    verify_proof(proof,docker('info','--format','{{.ID}}'),os.readlink('/proc/self/ns/net'))
    stack=Stack.create(tmp_path/'agent-crash')
    cfg=yaml.safe_load((ROOT/'deploy/config/sysbox/sysbox.yaml').read_text())
    cfg['run']['lease'].update(claim_ttl='15s',renew_interval='2s',renew_ttl='15s')
    cfg['supervisor']['interval']='1s'
    stack.artifact_dir.mkdir(parents=True,exist_ok=True)
    config=stack.artifact_dir/'sysbox.yaml';config.write_text(yaml.safe_dump(cfg))
    override=stack.artifact_dir/'crash.yaml';override.write_text('services:\n'+''.join(f'  {name}:\n    volumes:\n      - {config}:/etc/sysbox/sysbox.yaml:ro\n' for name in ['sysbox-api','sysbox-agent']))
    stack.compose_files=(*stack.compose_files,override)
    flow=None;clean=False;success=False;agent=None
    try:
        endpoints=stack.start();admin=AdminSession().login(endpoints)
        provider=APIClient(endpoints.sysbox,HTTPTransport(cookie_opener()))
        make_bundles(ROOT/'campaigns/scenarios/archive/L1-struts2-v1',tmp_path/'bundles')
        flow=CompetitionFlow(admin,Report(),CampaignFixture('e2e-agent-crash','Agent crash recovery',[Team('team','Team')],['fast','slow']),scenario_root=tmp_path/'bundles', absence_probe=CleanupAssertions.for_stack(stack).verify)
        prepared=flow.prepare();flow.open();rows=flow.wait_ready()
        target=next(row for row in rows if row['scenario_revision_id']==prepared.revision_ids['slow'])
        client=team_session(endpoints,prepared.teams[0]['team_token'])
        client.post('/v1/contestant/assignments/'+target['assignment_id']+'/activate')
        receipt=wait_for('admitted slow run',lambda:read_receipt(stack,flow.campaign_id,target['assignment_id']))
        node=wait_for('checkpointed real node and held check',lambda:gate_node(provider,receipt))
        before=provider.get('/v1/runs/'+receipt['external_ref'])
        assert before['status']=='running'
        assert isinstance(before.get('attempt'),int) and before['attempt']>0
        assert before.get('lease_owner')
        agent=owned_agent(stack)
        before_process=json.loads(docker('inspect',agent))[0]['State']
        old_heartbeat=next(a['last_heartbeat'] for a in provider.get('/v1/agents')['agents'] if a['id']==before['agent_id'])
        with paused_control_plane(stack):
            docker('update','--restart=no',agent)
            docker('kill','--signal=KILL',agent)
            assert json.loads(docker('inspect',agent))[0]['State']['Running'] is False
            def expired():
                run=provider.get('/v1/runs/'+receipt['external_ref'])
                return run if run['status']=='failed' else None
            failed=wait_for('authoritative expired run',expired,timeout=90)
            assert failed.get('recoverable') is True
            wait_for('acknowledged command terminal projection',lambda:command_status(stack,receipt['external_ref'])=='failed' or None,timeout=30)
            docker('start',agent)
            def replacement_connected():
                state=json.loads(docker('inspect',agent))[0]['State']
                if not state['Running'] or state['StartedAt']==before_process['StartedAt']:return None
                current=next(a for a in provider.get('/v1/agents')['agents'] if a['id']==before['agent_id'])
                newer=datetime.fromisoformat(current['last_heartbeat'].replace('Z','+00:00'))>datetime.fromisoformat(old_heartbeat.replace('Z','+00:00'))
                return current if newer and current['status']=='online' else None
            wait_for('replacement process fresh heartbeat',replacement_connected,timeout=90)
            after=provider.get('/v1/runs/'+receipt['external_ref'])
            assert after['status']=='failed' and after.get('attempt')==before.get('attempt')
            nodes=docker('ps','-q','--filter','label=sysbox.topology='+receipt['topology']).split()
            assert nodes==[node] or nodes==[node[:12]],'agent restart duplicated the admitted topology'
            assert read_receipt(stack,flow.campaign_id,target['assignment_id'])['external_ref']==receipt['external_ref']
        flow.archive();flow.best_effort_cleanup()
        clean=CleanupAssertions.for_stack(stack).verify(flow.campaign_id).clean
        assert clean,'crashed run ownership not cleaned after explicit archive intent'
        (stack.artifact_dir/'agent-crash-proof.json').write_text(json.dumps({'run_id':receipt['external_ref'],'operation_key':receipt['operation_key'],'status_after_expiry':failed['status'],'same_attempt_after_restart':True,'same_node_after_restart':True,'command_terminal':True,'cleanup_verified':True},indent=2))
        success=True
    finally:
        if agent:
            subprocess.run(['docker','start',agent],capture_output=True)
            subprocess.run(['docker','update','--restart=unless-stopped',agent],capture_output=True)
        if flow:
            flow.best_effort_cleanup()
            try:clean=CleanupAssertions.for_stack(stack).verify(flow.campaign_id).clean
            except Exception:clean=False
        try:stack.capture_diagnostics()
        finally:
            if success and clean:stack.stop()
            else:print('RETAINED',stack.project,'with crash evidence and journal',flush=True)
