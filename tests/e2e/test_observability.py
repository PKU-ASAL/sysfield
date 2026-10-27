"""Real Tetragon → topology files/Loki → authorized gateway and process metrics.

No event/Loki mocks: probes execute inside platform-created challenge nodes.
Every positive assertion identifies this run's fresh marker. Fault tests restore
services in finally blocks; the campaign is archived before stack teardown.
"""
from __future__ import annotations
from dataclasses import dataclass, replace
import json
from pathlib import Path
import secrets
import shutil
import time
import urllib.parse
import urllib.request
import yaml
import pytest

from tests.e2e.harness.api import APIClient, APIError, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, Team, load_fixture
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack
from tests.e2e.harness.observability import (
    OBSERVABILITY_PROFILES, docker, emit_probe, find_file_event, gateway_events,
    get_text, has_loki_event, process_metric, raw_marker_seen, scoped_response, service_id,
    topology_container, wait_sensor, wait_until,
)

ROOT=Path(__file__).resolve().parents[2]


@dataclass
class ObservedTeam:
    client: APIClient
    assignment: str
    topology: str
    container: str


@dataclass
class ObservedPlatform:
    stack: Stack
    flow: CompetitionFlow
    teams: list[ObservedTeam]
    files: Path


@pytest.fixture(scope='module')
def observed(tmp_path_factory):
    artifacts=tmp_path_factory.mktemp('e2e-observability')
    stack=Stack.create(artifacts,profiles=OBSERVABILITY_PROFILES)
    flow=None
    try:
        endpoints=stack.start()
        wait_sensor(stack)
        # Keep real scenario publication and runtime provisioning; only add a
        # controlled liveness declaration to a temporary copy of the L1 bundle.
        scenarios=artifacts/'scenarios';scenario=scenarios/'observability'
        shutil.copytree(ROOT/'campaigns/scenarios/test-L1-struts2-rce',scenario)
        sla=yaml.safe_load((scenario/'sla.yaml').read_text())
        sla['sla']['internal'].append({'service':'observability-probe','node':'web','process':{'binary':'sleep','args':'731'}})
        (scenario/'sla.yaml').write_text(yaml.safe_dump(sla))
        fixture=replace(load_fixture(ROOT/'tests/e2e/fixtures/campaign.yaml'),campaign_id='e2e-obs',scenarios=['observability'],
                        teams=[Team('red-a','Red A'),Team('blue-a','Blue A'),Team('red-b','Red B'),Team('blue-b','Blue B')],
                        pairings=(('red-a','blue-a'),('red-b','blue-b')))
        admin=AdminSession().login(endpoints)
        flow=CompetitionFlow(admin,Report(),fixture,scenario_root=scenarios, absence_probe=CleanupAssertions.for_stack(stack).verify)
        prepared=flow.prepare();flow.open();rows=flow.wait_ready()
        teams=[]
        tokens={team['team_id']:team['team_token'] for team in prepared.teams}
        for red_team_id,blue_team_id in fixture.pairings:
            row=next(r for r in rows if r['team_id']==red_team_id and r['active'])
            topology=row['topology_name']
            teams.append(ObservedTeam(team_session(endpoints,tokens[blue_team_id]),row['assignment_id'],topology,topology_container(topology)))
        yield ObservedPlatform(stack,flow,teams,artifacts/'state/campaigns/observations')
    finally:
        clean = flow is None
        try:
            if flow:
                flow.best_effort_cleanup()
                if flow.campaign_id:
                    cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
                    clean = cleanup.clean
                    assert clean, cleanup.residual()
                else:
                    clean = True
        finally:
            try:
                stack.capture_diagnostics()
            finally:
                if clean:
                    stack.stop()
                else:
                    pytest.exit(f'RETAINED {stack.project}: cleanup unconfirmed; journal preserved', returncode=1)


def assert_query(team,marker,started,kind='process_exec',function=None):
    return wait_until('fresh marker through authorized gateway',lambda:has_loki_event(gateway_events(team.client,team.assignment,started,kind),team.topology,marker,kind=kind,function=function))


def test_sensor_policy_and_consumers_ready(observed):
    wait_sensor(observed.stack)
    # Readiness does not by itself stand in for the event assertions below.
    assert observed.teams[0].topology!=observed.teams[1].topology


def test_real_exec_exit_file_and_tcp_events_reach_files_and_gateway(observed):
    team=observed.teams[0]
    marker,started=emit_probe(team.container)
    for kind,function in [('process_exec',None),('process_exit',None),('process_kprobe','security_file_open'),('process_kprobe','tcp_connect')]:
        event=wait_until(f'{kind}/{function} for {marker} in topology file',lambda:find_file_event(observed.files,team.topology,marker,kind,function))
        if function=='tcp_connect':
            assert any(arg.get('sock_arg',{}).get('dport')==8080 for arg in event[kind].get('args',[])), 'expected the real local web connection'
        assert_query(team,marker,started,kind,function)


def test_events_and_queries_remain_team_scoped(observed):
    own,other=observed.teams
    own_marker,own_start=emit_probe(own.container)
    other_marker,other_start=emit_probe(other.container)
    assert_query(own,own_marker,own_start)
    assert_query(other,other_marker,other_start)  # foreign stream really exists
    wait_until('other file control',lambda:find_file_event(observed.files,other.topology,other_marker,'process_exec'))
    assert find_file_event(observed.files,own.topology,other_marker,'process_exec') is None
    response=gateway_events(own.client,own.assignment,min(own_start,other_start))
    assert has_loki_event(response,own.topology,own_marker)
    assert scoped_response(response,own.topology,other_marker)
    with pytest.raises(APIError) as denied:
        gateway_events(own.client,other.assignment,other_start)
    assert denied.value.status==403
    with pytest.raises(APIError) as injected:
        gateway_events(own.client,own.assignment,own_start,'process_exec"} or {topology="foreign')
    assert injected.value.status==400
    anonymous=APIClient(own.client.base_url,HTTPTransport(cookie_opener()))
    with pytest.raises(APIError) as unauthenticated:
        gateway_events(anonymous,own.assignment,own_start)
    assert unauthenticated.value.status==401


def test_unlabelled_container_events_are_not_archived(observed):
    marker='cfobs-decoy-'+secrets.token_hex(8)
    web=service_id(observed.stack,'web')
    def emit():
        docker('exec',web,'sh','-c',f'mkdir -p /tmp/{marker}; cp /bin/busybox /tmp/{marker}/busybox; /tmp/{marker}/busybox echo probe')
    try:
        raw_marker_seen(observed.stack,marker,emit)
        # Positive collector control after the raw event prevents a dead pipeline
        # from satisfying the exclusion assertion.
        own=observed.teams[0];control,started=emit_probe(own.container)
        wait_until('collector control',lambda:find_file_event(observed.files,own.topology,control,'process_exec'))
        assert_query(own,control,started)
        deadline=time.monotonic()+3
        while time.monotonic()<deadline:
            for folder in observed.files.iterdir():
                if folder.is_dir(): assert find_file_event(observed.files,folder.name,marker,'process_exec') is None
            time.sleep(0.25)
    finally:
        docker('exec',web,'rm','-rf','/tmp/'+marker)


def assert_process_lifecycle(observed,*,check_prometheus):
    team=observed.teams[0]
    pidfile='/tmp/cfobs-pid-'+secrets.token_hex(8)
    pid=None
    docker('exec','-d',team.container,'sh','-c',f'echo $$ > {pidfile}; exec sleep 731')
    def metrics():return process_metric(get_text(f"http://127.0.0.1:{observed.stack.ports['process_exporter']}/metrics"),team.topology)
    def prometheus(value):
        query='process_alive{topology='+json.dumps(team.topology)+',service="observability-probe"}'
        payload=json.loads(get_text(f"http://127.0.0.1:{observed.stack.ports['prometheus']}/api/v1/query?"+urllib.parse.urlencode({'query':query})))
        return any(r.get('metric',{}).get('topology')==team.topology and float(r['value'][1])==value for r in payload.get('data',{}).get('result',[]))
    try:
        wait_until('live process metric',lambda:metrics()==1)
        if check_prometheus:wait_until('Prometheus scraped live process',lambda:prometheus(1),timeout=90)
        pid=docker('exec',team.container,'cat',pidfile).stdout.strip()
        assert pid.isdigit()
        docker('exec',team.container,'kill','-TERM',pid)
        wait_until('exited process metric',lambda:metrics()==0)
        if check_prometheus:wait_until('Prometheus scraped process exit',lambda:prometheus(0),timeout=90)
    finally:
        if pid is None:
            result=docker('exec',team.container,'cat',pidfile,check=False)
            pid=result.stdout.strip()
        if pid.isdigit():docker('exec',team.container,'kill','-TERM',pid,check=False)
        docker('exec',team.container,'rm','-f',pidfile,check=False)


def test_process_exec_exit_updates_exporter_and_prometheus(observed):
    assert_process_lifecycle(observed,check_prometheus=True)


@pytest.mark.parametrize('service',['tetragon','cyberfield-obs','cyberfield-process-exporter'])
def test_fresh_events_resume_after_component_restart(observed,service):
    team=observed.teams[0]
    before,started=emit_probe(team.container);assert_query(team,before,started)
    observed.stack._compose('restart',service)
    wait_sensor(observed.stack)
    # Consumers may still be reconnecting when the sensor first reports ready.
    # Repeatedly emit the same fresh marker until both real sinks observe it.
    marker='cfobs-recovery-'+secrets.token_hex(8);started=time.time_ns()
    def recovered():
        docker('exec',team.container,'sh','-c',f'echo probe > /tmp/{marker}; cat /tmp/{marker}')
        return (find_file_event(observed.files,team.topology,marker,'process_exec') and
                has_loki_event(gateway_events(team.client,team.assignment,started),team.topology,marker))
    wait_until('new events after '+service+' restart',recovered)
    if service in ('tetragon','cyberfield-process-exporter'):
        assert_process_lifecycle(observed,check_prometheus=False)


def test_loki_outage_keeps_files_and_new_queries_recover(observed):
    team=observed.teams[0]
    observed.stack._compose('stop','loki')
    try:
        marker,started=emit_probe(team.container)
        wait_until('file survives Loki outage',lambda:find_file_event(observed.files,team.topology,marker,'process_exec'))
        outage_start=started
        # Restart the producer while Loki is absent: recovery must use disk, not memory.
        observed.stack._compose('restart','cyberfield-obs')
        with pytest.raises(APIError) as unavailable:gateway_events(team.client,team.assignment,started)
        assert unavailable.value.status==502
    finally:
        observed.stack._compose('start','loki')
        wait_sensor(observed.stack)
    fresh,started=emit_probe(team.container)
    assert_query(team,fresh,started)
    assert find_file_event(observed.files,team.topology,marker,'process_exec')
    assert_query(team,marker,outage_start)
    # Outage evidence must survive producer restart and appear with its original timestamp.


def test_observation_references_are_persisted_and_team_scoped(observed):
    own,other=observed.teams
    marker,started=emit_probe(own.container)
    wait_until('file before reference',lambda:find_file_event(observed.files,own.topology,marker,'process_exec'))
    def references():
        rows=own.client.get(f'/v1/assignments/{own.assignment}/observations')['observations']
        return [row for row in rows if row['source']=='tetragon-jsonl' and row['external_ref']=='campaigns/observations/'+own.topology]
    rows=wait_until('persistent observation reference',references)
    assert len(rows)==1
    assert rows[0]['metadata']['topology']==own.topology
    with pytest.raises(APIError) as denied:
        own.client.get(f'/v1/assignments/{other.assignment}/observations')
    assert denied.value.status==403


def test_durable_exporter_recovers_same_exec_and_offline_exit(observed):
    """Restart reads a snapshot; the later exit is consumed without a new exec."""
    team = observed.teams[0]
    pidfile = '/tmp/cfobs-durable-' + secrets.token_hex(8)
    pid = None
    stopped = False
    exporter = 'cyberfield-process-exporter'

    def metric():
        return process_metric(get_text(f"http://127.0.0.1:{observed.stack.ports['process_exporter']}/metrics"), team.topology)

    def snapshot():
        container = service_id(observed.stack, exporter)
        return json.loads(docker('exec', container, 'cat', '/var/lib/process-exporter/state.json').stdout)

    def matching_exec(state):
        return [p['ExecID'] for p in (state.get('alive') or []) if p['Topology'] == team.topology and p['Service'] == 'observability-probe']

    def exit_archived(exec_id):
        for segment in (observed.files / team.topology).glob('events-*.jsonl'):
            with segment.open() as source:
                for line in source:
                    if not line.endswith('\n'):
                        continue
                    event = json.loads(line)
                    if event.get('process_exit', {}).get('process', {}).get('exec_id') == exec_id:
                        return event
        return None

    try:
        docker('exec', '-d', team.container, 'sh', '-c', f'echo $$ > {pidfile}; exec sleep 731')
        wait_until('durable live metric', lambda: metric() == 1)
        exec_ids = wait_until('snapshot includes actual exec', lambda: matching_exec(snapshot()))
        assert len(exec_ids) == 1
        exec_id = exec_ids[0]
        pid = docker('exec', team.container, 'cat', pidfile).stdout.strip()
        assert pid.isdigit()
        observed.stack._compose('restart', exporter)
        wait_until('same live process restored without new exec', lambda: metric() == 1 and matching_exec(snapshot()) == [exec_id])
        observed.stack._compose('stop', exporter)
        stopped = True
        docker('exec', team.container, 'kill', '-TERM', pid)
        event = wait_until('exit committed while exporter stopped', lambda: exit_archived(exec_id))
        assert event.get('event_id')
        observed.stack._compose('start', exporter)
        stopped = False
        wait_until('offline exit replayed without emitting replacement exec', lambda: metric() == 0 and exec_id not in matching_exec(snapshot()))
        proof = {'topology': team.topology, 'exec_id': exec_id, 'exit_event_id': event['event_id'], 'restored_live': True, 'offline_exit_replayed': True}
        (observed.files.parent / 'durable-exporter-proof.json').write_text(json.dumps(proof, indent=2))
    finally:
        if stopped:
            observed.stack._compose('start', exporter)
        if pid is None:
            pid = docker('exec', team.container, 'cat', pidfile, check=False).stdout.strip()
        if pid.isdigit():
            docker('exec', team.container, 'kill', '-TERM', pid, check=False)
        docker('exec', team.container, 'rm', '-f', pidfile, check=False)


def test_sensor_archive_survives_loki_consumer_stopped_30_seconds(observed):
    """Source capture and process metrics continue while the Loki consumer is offline."""
    team=observed.teams[0];stack=observed.stack
    marker='cfobs-source-'+secrets.token_hex(8)
    pidfile='/tmp/'+marker+'.pid'
    consumers=['cyberfield-obs']
    pid=None;stopped=False;started=time.time_ns()

    def source_ready():
        address=stack.service_ip('tetragon')
        with urllib.request.urlopen(f'http://{address}:2113/ready',timeout=5) as response:
            return response.status==200

    def committed(kind,exec_id=None):
        folder=observed.files/team.topology
        manifest=json.loads((folder/'manifest.json').read_text())
        # Same read-only publication barrier as the production consumers.
        import os
        fd=os.open(folder,os.O_RDONLY|os.O_DIRECTORY)
        try:os.fsync(fd)
        finally:os.close(fd)
        for segment in manifest['segments']:
            assert Path(segment['file']).name==segment['file']
            remaining=segment['bytes']
            with (folder/segment['file']).open('rb') as stream:
                while remaining:
                    line=stream.readline(min(remaining,64<<20)+1)
                    assert line.endswith(b'\n') and len(line)<=remaining
                    remaining-=len(line)
                    if marker.encode() not in line and exec_id is None:continue
                    event=json.loads(line);process=event.get(kind,{}).get('process',{})
                    if process.get('binary','').endswith('/sleep') and (process.get('exec_id')==exec_id if exec_id else marker in process.get('binary','')):
                        return event
        return None

    def loki_has(event,kind):
        response=gateway_events(team.client,team.assignment,started,kind)
        return any(json.loads(line).get('event_id')==event['event_id'] for stream in response.get('data',{}).get('result',[]) for _,line in stream.get('values',[]))

    try:
        wait_until('sensor-owned source ready',source_ready)
        stack._compose('stop',*consumers);stopped=True;stop_time=time.monotonic()
        # A private copy retains binary basename sleep and args731 for the SLA,
        # with marker identity in its executable path (not uncertain argv0).
        docker('exec',team.container,'sh','-c',f'mkdir /tmp/{marker}; cp /bin/sleep /tmp/{marker}/sleep')
        docker('exec','-d',team.container,'sh','-c',f'echo $$ > {pidfile}; exec /tmp/{marker}/sleep 731')
        event=wait_until('source commits exec while consumers stopped',lambda:committed('process_exec'))
        exec_id=event['process_exec']['process']['exec_id'];assert event.get('event_id')
        wait_until('process exporter remains live during Loki consumer outage',lambda:process_metric(get_text(f"http://127.0.0.1:{stack.ports['process_exporter']}/metrics"),team.topology)==1)
        pid=docker('exec',team.container,'cat',pidfile).stdout.strip();assert pid.isdigit()
        docker('exec',team.container,'kill','-TERM',pid)
        exited=wait_until('source commits exit while consumers stopped',lambda:committed('process_exit',exec_id))
        assert exited.get('event_id') and exited['event_id']!=event['event_id']
        while time.monotonic()-stop_time<30:
            assert source_ready(),'source became unavailable during downstream outage'
            time.sleep(max(0,min(2,30-(time.monotonic()-stop_time))))
        stack._compose('start',*consumers);stopped=False
        wait_until('same archived exec reaches Loki without re-emission',lambda:loki_has(event,'process_exec'))
        wait_until('same archived exit reaches Loki without re-emission',lambda:loki_has(exited,'process_exit'))
        wait_until('exporter replays offline exec and exit',lambda:process_metric(get_text(f"http://127.0.0.1:{stack.ports['process_exporter']}/metrics"),team.topology)==0)
        (stack.artifact_dir/'source-consumer-outage-proof.json').write_text(json.dumps({'exec_id':exec_id,'exec_event_id':event['event_id'],'exit_event_id':exited['event_id'],'consumer_outage_seconds':30,'source_capture_continued':True,'loki_same_ids':True,'exporter_exit_replayed':True},indent=2))
    finally:
        if stopped:stack._compose('start',*consumers)
        if pid is None:pid=docker('exec',team.container,'cat',pidfile,check=False).stdout.strip()
        if pid.isdigit():docker('exec',team.container,'kill','-TERM',pid,check=False)
        docker('exec',team.container,'rm','-f',pidfile,check=False)
        docker('exec',team.container,'rm','-rf','/tmp/'+marker,check=False)
