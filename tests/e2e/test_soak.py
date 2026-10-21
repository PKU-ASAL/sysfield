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
from tests.e2e.test_resource_execution import make_bundles, read_receipt, gate_node, RELEASE, require_node_owner, _inspect

pytestmark=pytest.mark.skipif(os.environ.get('E2E_SOAK')!='1',reason='explicit private-daemon soak only')


def verify_proof(proof,daemon,netns):
    if daemon!=proof.get('inner_daemon') or daemon==proof.get('outer_daemon'):
        raise ValueError('soak Docker daemon is not isolated')
    if netns!=proof.get('inner_netns') or netns==proof.get('outer_netns'):
        raise ValueError('soak network namespace is not isolated')


def validate_samples(samples,clean):
    assert samples,'no stability evidence'
    assert all(s['blocked']==0 for s in samples),'blocked/failed runtime ownership'
    assert all(s['max_operation_age']<=900 for s in samples),'operation exceeded bounded scenario/cleanup budget'
    if clean:
        assert all(samples[-1][key]==0 for key in ('unfinished','leases','packages','subnets')),'unreleased runtime ownership'


def select_target(rows,revisions,slow):
    if slow:return next(r for r in rows if r['scenario_revision_id']==revisions['slow'])
    return next(r for r in rows if r['scenario_revision_id'] in (revisions['first'],revisions['second']) and not r['active'])


def reset_target(targets,slow_assignment,cycle):
    fast=[assignment for _,assignment in targets if assignment!=slow_assignment]
    return fast[cycle%len(fast)]


def require_package(payload):
    if not payload.get('bundle_zip_base64') or not payload.get('wireguard_config'):
        raise AssertionError('generated access package is incomplete')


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
            try:
                rss=next((int(l.split()[1]) for l in status.read_text().splitlines() if l.startswith('VmRSS:')),0)
                result['services'][labels['com.docker.compose.service']]={'rss_kib':rss,'fds':len(list(Path(f'/proc/{pid}/fd').iterdir()))}
            except FileNotFoundError:pass  # Service restarted during read-only sample.
    result['cpu']=json.loads('['+','.join(docker('stats','--no-stream','--format','{{json .}}',*ids).splitlines())+']')
    for row in result['cpu']:
        for key in list(row):
            if key not in {'CPUPerc','MemUsage','PIDs','Name'}:del row[key]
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
        hcl=copies/'second/sysbox/field.sysbox.hcl'
        hcl.write_text(hcl.read_text()+'\n# Distinct immutable revision for switch workload.\n')
        make_bundles(ROOT/'campaigns/scenarios/test-L1-struts2-rce',copies)
        fixture=CampaignFixture('e2e-soak','Runtime stability soak',[Team(f'team-{i}',f'Team {i}') for i in range(teams)],['first','second','slow'])
        flow=CompetitionFlow(admin,Report(),fixture,scenario_root=copies,ready_timeout=600,cleanup_timeout=300, absence_probe=CleanupAssertions.for_stack(stack).verify)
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
            cycle_started=time.monotonic()
            rows=admin.get(f'/v1/campaigns/{flow.campaign_id}/assignments')['assignments']
            targets=[]
            slow_started=None;slow_container=None;slow_assignment=None;slow_released=False
            provider=APIClient(endpoints.sysbox,HTTPTransport(cookie_opener()))
            for team_index,(team,client) in enumerate(zip(prepared.teams,clients)):
                own=[r for r in rows if r['team_id']==team['team_id']]
                target=select_target(own,prepared.revision_ids,cycles==0 and team_index==0 and duration>=1800)
                if target['scenario_revision_id']==prepared.revision_ids['slow']:slow_assignment=target['assignment_id']
                client.post('/v1/contestant/assignments/'+target['assignment_id']+'/activate')
                targets.append((client,target['assignment_id']))
            deadline=time.monotonic()+600
            while True:
                current=admin.get(f'/v1/campaigns/{flow.campaign_id}/assignments')['assignments']
                active=[r for r in current if r['active']]
                assert not any(r.get('outcome')=='failed' for r in active),'active assignment failed'
                if slow_assignment and not slow_released:
                    receipt=read_receipt(stack,flow.campaign_id,slow_assignment)
                    if receipt and slow_container is None:
                        slow_container=gate_node(provider,receipt)
                        if slow_container:slow_started=time.monotonic()
                    others=[r for r in active if r['assignment_id']!=slow_assignment]
                    if slow_container and time.monotonic()-slow_started>=120 and len(others)==teams-1 and all(r.get('outcome')=='ready' for r in others):
                        for other_client,other_id in targets:
                            if other_id!=slow_assignment:
                                require_package(other_client.post('/v1/contestant/assignments/'+other_id+'/provision'))
                        require_node_owner(_inspect(slow_container),receipt['topology'])
                        docker('exec',slow_container,'sh','-c',f'touch {RELEASE}')
                        slow_released=True
                        (stack.artifact_dir/'slow-team-proof.json').write_text(json.dumps({'other_teams':teams-1,'gate_held_seconds':time.monotonic()-slow_started,'others_ready_and_provisioned_before_release':True}))
                if len(active)==teams and all(r.get('outcome')=='ready' for r in active):break
                assert time.monotonic()<deadline,'ready deadline exceeded'
                assert not errors,errors
                time.sleep(1)
            for client,assignment in targets:
                package=client.post('/v1/contestant/assignments/'+assignment+'/provision')
                require_package(package)
            # Reset one team per cycle to exercise retained-generation cleanup.
            switch_seconds=time.monotonic()-cycle_started
            reset_started=time.monotonic()
            reset_id=reset_target(targets,slow_assignment,cycles)
            admin.reset_environment(reset_id)
            deadline=time.monotonic()+600
            while admin.get('/v1/assignments/'+reset_id).get('outcome')!='ready':
                assert time.monotonic()<deadline,'reset readiness timeout'
                time.sleep(1)
            with (stack.artifact_dir/'cycles.jsonl').open('a') as stream:
                stream.write(json.dumps({'cycle':cycles,'switch_and_provision_seconds':switch_seconds,'reset_seconds':time.monotonic()-reset_started})+'\n')
            cycles+=1
            assert not errors,errors
            if cycles==1:stack._compose('restart','cyberfieldd')
            if cycles==2:stack.restart_sysbox_api()
            remaining=duration-(time.monotonic()-workload_started)
            if remaining>0:stopping.wait(min(30,remaining))
        assert cycles>=3 if duration>=1800 else cycles>=1
        archive_started=time.monotonic()
        flow.archive();flow.best_effort_cleanup()
        clean=CleanupAssertions.for_stack(stack).verify(flow.campaign_id).clean
        assert clean,'authoritative cleanup failed'
        stopping.set();sampler.join(timeout=35)
        assert not sampler.is_alive(),'sampler did not stop'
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
            (stack.artifact_dir/'soak-result.json').write_text(json.dumps({'success':success,'cleanup_verified':clean,'teams':teams,'requested_seconds':duration,'cycles':cycles,'samples':len(samples),'errors':errors,'workers':stack.reconcile_workers,'max_lock_waiters':max((s['db_waiters'] for s in samples),default=0),'max_operation_age_seconds':max((s['max_operation_age'] for s in samples),default=0)},indent=2))
            if success and clean:stack.stop()
            else:print('RETAINED',stack.project,'for recovery',flush=True)
