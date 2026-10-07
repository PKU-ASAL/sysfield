"""Real 10-team/30-minute lifecycle soak, only on a proven private daemon."""
from __future__ import annotations
import json
import os
from pathlib import Path
import shutil
import subprocess
import threading
import time

import pytest

from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CampaignFixture, CompetitionFlow, Team
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack, ROOT

pytestmark=pytest.mark.skipif(os.environ.get('E2E_SOAK')!='1',reason='explicit private-daemon soak only')


def verify_proof(proof,daemon,netns):
    if daemon!=proof.get('inner_daemon') or daemon==proof.get('outer_daemon'):
        raise ValueError('soak Docker daemon is not isolated')
    if netns!=proof.get('inner_netns') or netns==proof.get('outer_netns'):
        raise ValueError('soak network namespace is not isolated')


def validate_samples(samples,clean):
    assert samples,'no stability evidence'
    assert all(s['blocked']==0 for s in samples),'blocked/failed runtime ownership'
    if clean:
        assert all(samples[-1][key]==0 for key in ('unfinished','leases','packages','subnets')),'unreleased runtime ownership'


def docker(*args):
    return subprocess.check_output(['docker',*args],text=True,timeout=30).strip()


def sample(stack,started):
    query="""SELECT json_build_object(
     'unfinished',(SELECT count(*) FROM assignment_runtime_operations WHERE status NOT IN ('succeeded','handed_off')),
     'blocked',(SELECT count(*) FROM assignment_runtime_operations WHERE status IN ('blocked','failed','apply_failed')),
     'max_operation_age',COALESCE((SELECT max(EXTRACT(EPOCH FROM clock_timestamp()-created_at)) FROM assignment_runtime_operations WHERE status NOT IN ('succeeded','handed_off')),0),
     'leases',(SELECT count(*) FROM access_leases WHERE deregistered_at IS NULL),
     'packages',(SELECT count(*) FROM provisioned_packages),
     'subnets',(SELECT count(*) FROM assignment_subnets WHERE released_at IS NULL),
     'db_waiters',(SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock'),
     'lock_waits',(SELECT count(*) FROM pg_locks WHERE NOT granted))"""
    pg=stack._compose('ps','-q','postgres',capture_output=True).stdout.strip()
    result=json.loads(docker('exec',pg,'psql','-U','cyberfield','-d','cyberfield','-Atc',query))
    ids=stack._compose('ps','-q',capture_output=True).stdout.split()
    infos=json.loads(docker('inspect',*ids))
    result['services']={}
    for info in infos:
        labels=info['Config'].get('Labels',{})
        assert labels.get('com.docker.compose.project')==stack.project
        pid=info['State']['Pid'];status=Path(f'/proc/{pid}/status')
        if pid and status.exists():
            rss=next((int(l.split()[1]) for l in status.read_text().splitlines() if l.startswith('VmRSS:')),0)
            result['services'][labels['com.docker.compose.service']]={'rss_kib':rss,'fds':len(list(Path(f'/proc/{pid}/fd').iterdir()))}
    result['scenario_containers']=len(docker('ps','-aq','--filter','label=sysbox.topology').split())
    result['docker_bytes_used']=shutil.disk_usage('/var/lib/docker').used
    result['docker_bytes_free']=shutil.disk_usage('/var/lib/docker').free
    result['elapsed_seconds']=time.monotonic()-started
    assert result['docker_bytes_free']>8*1024**3,'isolated daemon disk budget nearly exhausted'
    return result


def prepare_images(stack):
    platform=os.environ['E2E_SOAK_PLATFORM_IMAGE'];web=os.environ['E2E_SOAK_WEB_IMAGE'];mock=os.environ['E2E_SOAK_MOCK_IMAGE']
    services={name:platform for name in ['cyberfieldd','cyberfield-wg','cyberfield-gateway','cyberfield-obs','cyberfield-process-exporter','resource-exporter','sla-collector']}
    services.update(web=web,**{'mock-uaaa':mock})
    path=stack.artifact_dir/'images.yaml';path.parent.mkdir(parents=True,exist_ok=True)
    path.write_text('services:\n'+''.join(f'  {name}:\n    image: {json.dumps(image)}\n    build: !reset null\n' for name,image in services.items()))
    stack.compose_files=(*stack.compose_files,path)


def test_runtime_stability(tmp_path):
    proof=json.loads(Path(os.environ['E2E_SOAK_PROOF']).read_text())
    verify_proof(proof,docker('info','--format','{{.ID}}'),os.readlink('/proc/self/ns/net'))
    duration=int(os.environ.get('E2E_SOAK_SECONDS','1800'));teams=int(os.environ.get('E2E_SOAK_TEAMS','10'))
    assert 60<=duration<=3600 and 2<=teams<=20
    stack=Stack.create(tmp_path/'soak');prepare_images(stack)
    flow=None;samples=[];errors=[];stopping=threading.Event();sampler=None;clean=False;success=False;cycles=0
    try:
        endpoints=stack.start();admin=AdminSession().login(endpoints)
        copies=tmp_path/'scenarios';copies.mkdir()
        for name in ['first','second']:
            shutil.copytree(ROOT/'campaigns/scenarios/test-L1-struts2-rce',copies/name)
        fixture=CampaignFixture('e2e-soak','Runtime stability soak',[Team(f'team-{i}',f'Team {i}') for i in range(teams)],['first','second'])
        flow=CompetitionFlow(admin,Report(),fixture,scenario_root=copies,ready_timeout=600,cleanup_timeout=300)
        prepared=flow.prepare();started=time.monotonic();flow.open();flow.wait_ready()
        clients=[team_session(endpoints,t['team_token']) for t in prepared.teams]
        def collect():
            while not stopping.is_set():
                try:
                    row=sample(stack,started);samples.append(row)
                    with (stack.artifact_dir/'samples.jsonl').open('a') as stream:stream.write(json.dumps(row)+'\n')
                except Exception as err:errors.append(type(err).__name__);return
                stopping.wait(5)
        sampler=threading.Thread(target=collect,daemon=True);sampler.start()
        workload_started=time.monotonic()
        while time.monotonic()-workload_started<duration:
            rows=admin.get(f'/v1/campaigns/{flow.campaign_id}/assignments')['assignments']
            targets=[]
            for team,client in zip(prepared.teams,clients):
                own=[r for r in rows if r['team_id']==team['team_id']]
                target=next(r for r in own if not r['active'])
                client.post('/v1/contestant/assignments/'+target['assignment_id']+'/activate')
                targets.append((client,target['assignment_id']))
            deadline=time.monotonic()+600
            while True:
                current=admin.get(f'/v1/campaigns/{flow.campaign_id}/assignments')['assignments']
                active=[r for r in current if r['active']]
                assert not any(r.get('outcome')=='failed' for r in active),'active assignment failed'
                if len(active)==teams and all(r.get('outcome')=='ready' for r in active):break
                assert time.monotonic()<deadline,'ready deadline exceeded'
                assert not errors,errors
                time.sleep(1)
            for client,assignment in targets:
                package=client.post('/v1/contestant/assignments/'+assignment+'/provision')
                assert package.get('bundle_zip_base64') and package.get('wireguard_config')
            # Reset one team per cycle to exercise retained-generation cleanup.
            reset_id=targets[cycles%teams][1]
            admin.post('/v1/assignments/'+reset_id+'/reset')
            deadline=time.monotonic()+600
            while admin.get('/v1/assignments/'+reset_id).get('outcome')!='ready':
                assert time.monotonic()<deadline,'reset readiness timeout'
                time.sleep(1)
            cycles+=1
            assert not errors,errors
            if cycles==1:stack._compose('restart','cyberfieldd')
            if cycles==2:stack.restart_sysbox_api()
            remaining=duration-(time.monotonic()-workload_started)
            if remaining>0:stopping.wait(min(30,remaining))
        assert cycles>=3 if duration>=1800 else cycles>=1
        flow.archive();flow.best_effort_cleanup()
        clean=CleanupAssertions.for_stack(stack).verify(flow.campaign_id).clean
        assert clean,'authoritative cleanup failed'
        stopping.set();sampler.join(timeout=35)
        samples.append(sample(stack,started));validate_samples(samples,True);assert not errors,errors
        success=True
    finally:
        stopping.set()
        if sampler:sampler.join(timeout=35)
        if flow:
            flow.best_effort_cleanup()
            try:clean=CleanupAssertions.for_stack(stack).verify(flow.campaign_id).clean
            except Exception:clean=False
        elif sampler is None:clean=True
        try:stack.capture_diagnostics()
        finally:
            (stack.artifact_dir/'soak-result.json').write_text(json.dumps({'success':success,'cleanup_verified':clean,'teams':teams,'requested_seconds':duration,'cycles':cycles,'samples':len(samples),'errors':errors,'workers':stack.reconcile_workers},indent=2))
            if clean:stack.stop()
            else:print('RETAINED',stack.project,'for recovery',flush=True)
