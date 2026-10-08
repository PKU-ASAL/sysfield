"""Real fault/resolve transitions with production alert durations; private daemon only."""
import json
import os
import time
import urllib.parse
import urllib.request
from pathlib import Path
import pytest
from tests.e2e.test_observability import observed
from tests.e2e.test_capture_pressure import private_capture_daemon
from tests.e2e.harness.observability import docker, service_id, emit_probe, find_file_event, wait_until, gateway_events, has_loki_event

pytestmark=pytest.mark.skipif(os.environ.get('E2E_SOAK')!='1',reason='explicit private fault acceptance only')


def prom_query(stack,expression):
    url=f"http://127.0.0.1:{stack.ports['prometheus']}/api/v1/query?"+urllib.parse.urlencode({'query':expression})
    with urllib.request.urlopen(url,timeout=5) as response:payload=json.load(response)
    assert payload.get('status')=='success'
    return payload['data']['result']


def metric(stack,name):
    result=prom_query(stack,name)
    assert len(result)==1,'metric missing or ambiguous: '+name
    return float(result[0]['value'][1])


def alert(stack,name):
    return bool(prom_query(stack,'ALERTS{alertname='+json.dumps(name)+',alertstate="firing"}'))


def test_real_observation_alert_faults_and_recovery(observed):
    stack=observed.stack;team=observed.teams[0];stopped=set();report={'complete':False,'transitions':[],'duration_policy':'unmodified production expressions and for durations; actual wall clock'}
    output=stack.artifact_dir/'observation-alert-faults.json'
    ids={s:service_id(stack,s) for s in ('loki','tetragon','cyberfield-obs','cyberfield-process-exporter')}
    def stop(*services):
        for s in services:docker('stop','--time','5',ids[s]);stopped.add(s)
    def start(*services):
        for s in services:docker('start',ids[s]);stopped.discard(s)
    def transition(name,predicate,timeout):
        began=time.monotonic();wait_until(name,predicate,timeout=timeout,interval=5)
        report['transitions'].append({'name':name,'seconds':time.monotonic()-began});output.write_text(json.dumps(report,indent=2))
    try:
        transition('expected profile metric',lambda:metric(stack,'cyberfield_observation_expected')==1,90)
        transition('initial replay diagnostics',lambda:metric(stack,'cyberfield_observation_replay_diagnostics_available')==1,90)
        stop('loki')
        marker,started=emit_probe(team.container)
        transition('source archive continues while Loki stopped',lambda:find_file_event(observed.files,team.topology,marker,'process_exec'),60)
        transition('backlog measured',lambda:metric(stack,'cyberfield_observation_replay_pending_bytes')>0,90)
        pending_since=metric(stack,'cyberfield_observation_replay_pending_since_timestamp_seconds');assert pending_since>0
        transition('backlog fires at original duration',lambda:alert(stack,'CyberFieldObservationReplayBacklog'),700)
        report['backlog_age_at_firing_seconds']=time.time()-pending_since
        assert report['backlog_age_at_firing_seconds']>=600,'production hold duration bypassed'
        start('loki')
        transition('archive marker is queryable after recovery',lambda:has_loki_event(gateway_events(team.client,team.assignment,started),team.topology,marker,kind='process_exec'),120)
        transition('backlog zero and alert resolved',lambda:metric(stack,'cyberfield_observation_replay_pending_bytes')==0 and not alert(stack,'CyberFieldObservationReplayBacklog'),120)
        # All observation processes offline: expected state must not depend on a
        # still-running consumer or process-exporter to report loss of capture.
        stop('tetragon','cyberfield-obs','cyberfield-process-exporter')
        transition('capture unavailable fires with consumers stopped',lambda:alert(stack,'CyberFieldObservationCaptureUnavailable'),180)
        transition('replay unavailable fires',lambda:alert(stack,'CyberFieldObservationReplayUnavailable'),90)
        start('tetragon','cyberfield-obs','cyberfield-process-exporter')
        transition('capture and replay alerts resolve',lambda:not alert(stack,'CyberFieldObservationCaptureUnavailable') and not alert(stack,'CyberFieldObservationReplayUnavailable') and metric(stack,'cyberfield_observation_capture_available')==1 and metric(stack,'cyberfield_observation_replay_diagnostics_available')==1,150)
        report['complete']=True
    finally:
        for service in tuple(stopped):
            docker('start',ids[service],check=False)
        output.write_text(json.dumps(report,indent=2))
