"""Explicit private-daemon capture pressure; independent of business soak."""
from __future__ import annotations
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import time
import urllib.parse
import urllib.request
import urllib.error
import pytest
from tests.e2e.test_observability import observed  # shared real owned-node fixture
from tests.e2e.test_soak import verify_proof
from tests.e2e.harness.capture_readers import ConcurrentReaders, reader_for, traverse, summarize, reason
from tests.e2e.harness.observability import docker, service_id, get_text

pytestmark=pytest.mark.skipif(os.environ.get('E2E_SOAK')!='1',reason='private capture pressure only')


@pytest.fixture(scope='module',autouse=True)
def private_capture_daemon():
    proof=json.loads(Path(os.environ['E2E_SOAK_PROOF']).read_text())
    daemon=docker('info','--format','{{.ID}}').stdout.strip()
    verify_proof(proof,daemon,os.readlink('/proc/self/ns/net'))


def marker_sequence(event,marker,total):
    process=event.get('process_exec',{}).get('process',{})
    if process.get('binary')!='/bin/true':return None
    match=re.fullmatch(re.escape(marker)+r'-(\d+)',process.get('arguments','').strip())
    if not match:return None
    sequence=int(match[1])
    return sequence if 1<=sequence<=total else None


def committed_sequences(folder,marker,total):
    path=folder/'manifest.json'
    if not path.exists():return set()
    manifest=json.loads(path.read_text());found=set()
    directory=os.open(folder,os.O_RDONLY|os.O_DIRECTORY)
    try:os.fsync(directory)
    finally:os.close(directory)
    assert manifest.get('version')==1
    for segment in manifest['segments']:
        name=segment['file'];assert re.fullmatch(r'events-\d{20}\.jsonl',name)
        remaining=segment['bytes'];assert isinstance(remaining,int) and remaining>=0
        with (folder/name).open('rb') as source:
            while remaining:
                line=source.readline(min(remaining,64*1024*1024)+1)
                assert line and line.endswith(b'\n') and len(line)<=remaining,'invalid committed record'
                remaining-=len(line)
                if marker.encode() not in line:continue
                value=marker_sequence(json.loads(line),marker,total)
                if value is not None:found.add(value)
    return found


def classify_stage(expected,found,loss_delta,drained):
    return expected==found and loss_delta==0 and drained


def workload_script(marker,total,rate):
    if not re.fullmatch(r'cfpressure-[a-f0-9]+',marker):raise ValueError('invalid marker')
    if not 1<=total<=5000 or rate not in (0,10,50,100):raise ValueError('outside pressure budget')
    pacing=f'if [ $((i % {rate//10})) -eq 0 ]; then sleep 0.1; fi;' if rate else ''
    return f'i=1; while [ "$i" -le {total} ]; do /bin/true "{marker}-$i" || exit 1; {pacing} i=$((i+1)); done; printf "%s\\n" "$((i-1))"'


def capture_metrics(stack):
    container=service_id(stack,'observation-consumer')
    source_names={'cyberfield_observation_capture_available','cyberfield_observation_committed_events_total','cyberfield_observation_last_commit_lag_seconds','cyberfield_observation_archive_bytes'}
    replay_names={'cyberfield_observation_replay_pending_files','cyberfield_observation_replay_pending_bytes','cyberfield_observation_replay_last_success_timestamp_seconds','cyberfield_observation_replay_errors_total'}
    values={}
    for endpoint,names in [('metrics',source_names),('replay-metrics',replay_names)]:
        text=docker('exec',container,'wget','-qO-',f'http://127.0.0.1:39893/{endpoint}').stdout
        observed={}
        for line in text.splitlines():
            parts=line.split()
            if len(parts)==2 and parts[0] in names:observed[parts[0]]=float(parts[1])
        assert names<=observed.keys(),f'{endpoint} diagnostics unavailable'
        values.update(observed)
    assert values['cyberfield_observation_capture_available']==1
    return values


def loss_counters(stack):
    # Query the source directly to avoid waiting for Prometheus scrape cadence.
    container=service_id(stack,'observation-consumer')
    text=docker('exec',container,'wget','-qO-','http://tetragon:2112/metrics').stdout
    names=('tetragon_notify_overflowed_events_total','tetragon_ringbuf_perf_event_lost_total','tetragon_ringbuf_queue_lost_total')
    values={name:0.0 for name in names};seen=set()
    for line in text.splitlines():
        if line.startswith('#'):continue
        fields=line.split()
        if len(fields)<2:continue
        name=fields[0].split('{',1)[0]
        if name in values:values[name]+=float(fields[1]);seen.add(name)
    assert set(names)<=seen,'sensor loss diagnostics incomplete'
    return values


def loki_sequences(stack,topology,marker,total,started,timeout=5):
    query='{topology='+json.dumps(topology)+',event_type="process_exec"} |= '+json.dumps(marker)
    params=urllib.parse.urlencode({'query':query,'start':str(started),'end':str(time.time_ns()),'limit':'5000','direction':'forward'})
    with urllib.request.urlopen(f"http://127.0.0.1:{stack.ports['loki']}/loki/api/v1/query_range?"+params,timeout=timeout) as response:
        payload=json.load(response)
    return parse_loki_sequences(payload,topology,marker,total)


def parse_loki_sequences(payload,topology,marker,total):
    if not isinstance(payload,dict) or payload.get('status')!='success':raise ValueError('invalid Loki response')
    data=payload.get('data')
    if not isinstance(data,dict) or data.get('resultType')!='streams' or not isinstance(data.get('result'),list):raise ValueError('invalid Loki stream response')
    found=set()
    for stream in data['result']:
        if not isinstance(stream,dict) or not isinstance(stream.get('stream'),dict) or not isinstance(stream.get('values'),list):raise ValueError('invalid Loki stream')
        labels=stream['stream']
        if labels.get('topology')!=topology or labels.get('event_type')!='process_exec' or any(not isinstance(k,str) or not isinstance(v,str) for k,v in labels.items()):raise ValueError('invalid Loki stream identity')
        for pair in stream['values']:
            if not isinstance(pair,list) or len(pair)!=2 or not all(isinstance(v,str) for v in pair) or not pair[0].isdigit():raise ValueError('invalid Loki record')
            event=json.loads(pair[1])
            if not isinstance(event,dict):raise ValueError('invalid Loki event')
            value=marker_sequence(event,marker,total)
            if value is not None:found.add(value)
    return found


def query_loki_once(fetch,deadline,clock=time.monotonic):
    remaining=deadline-clock()
    if remaining<=0:return {'sequences':None,'error':'DeadlineExceeded','timely':False}
    try:
        values=fetch(min(5,remaining))
        return {'sequences':values,'error':None,'timely':clock()<deadline}
    except urllib.error.HTTPError as error:
        if error.code not in (429,502,503,504):raise
        reason='HTTP'+str(error.code)
    except (TimeoutError,urllib.error.URLError) as error:
        reason=type(error).__name__
    return {'sequences':None,'error':reason,'timely':False}


def stage_required(discovery,rate,recovery):
    return not discovery or rate==10 or recovery


def stage_outcome(stage):
    if stage['verified']:return 'verified'
    losses=stage.get('sensor_loss_delta',{})
    if any(v<0 for v in losses.values()):return 'inconclusive'
    if any(v>0 for v in losses.values()):return 'confirmed_overload'
    if stage.get('archived') is not None and stage.get('expected') is not None and stage['archived']<stage['expected']:
        return 'confirmed_overload'
    if (stage.get('loki_read_within_deadline') and stage.get('loki_delivered') is not None
            and stage.get('expected') is not None and stage['loki_delivered']<stage['expected']):
        return 'confirmed_overload'
    return 'inconclusive'


def finish_report(report):
    report['measurements_complete']=True
    for stage in report['stages']:stage['outcome']=stage_outcome(stage)
    report['inconclusive']=any(s['outcome']=='inconclusive' for s in report['stages'])
    report['complete']=not report['inconclusive']
    report['all_stages_verified']=all(s['verified'] for s in report['stages'])
    report['capacity_boundary_found']=any(s['outcome']=='confirmed_overload' for s in report['stages'])
    report['highest_verified_actual_execs_per_second']=max((s['actual_execs_per_second'] for s in report['stages'] if s['requested_execs_per_second']>0 and s['verified'] and not s.get('recovery',False)),default=None)


def test_capture_pressure_staircase_and_burst(observed):
    team=observed.teams[0];stack=observed.stack
    output=stack.artifact_dir/'capture-pressure.json'
    discovery=os.environ.get('E2E_CAPTURE_DISCOVERY')=='1'
    report={'limits':{'readers_per_team':2,'reader_traversals':180,'reader_runtime_seconds':90,'traversal_pages':64,'traversal_seconds':30,'http_socket_timeout_seconds':5,'http_timeout_scope':'socket timeout, not a separate DNS/body total deadline; traversal checked after each page','quantiles':'per team and reader, successful pages only; team 0 receives generated writes, other teams are isolation controls'},'discovery':discovery,'stages':[],'scope':'test marker execs in a private daemon; no production capacity SLO','complete':False}
    try:
        for rate,total,recovery in [(10,300,False),(50,1500,False),(100,3000,False),(0,500,False),(10,100,True)]:
            marker='cfpressure-'+secrets.token_hex(8)
            before=loss_counters(stack);initial=capture_metrics(stack);started=time.time_ns();clock=time.monotonic()
            readers=ConcurrentReaders(observed.teams,started)
            process=subprocess.Popen(['docker','exec',team.container,'timeout','80','sh','-c',workload_script(marker,total,rate)],stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
            readers.begin()
            samples=[];stage={'recovery':recovery,'requested_execs_per_second':rate,'expected':total,'marker':marker,'samples':samples}
            report['stages'].append(stage)
            try:
                while process.poll() is None:
                    assert time.monotonic()-clock<90,'generator exceeded bounded execution window'
                    samples.append({'elapsed':time.monotonic()-clock,**capture_metrics(stack)})
                    time.sleep(2)
                stdout,_=process.communicate(timeout=5)
                assert process.returncode==0 and stdout.strip()==str(total),'generator did not confirm all executions'
            finally:
                stage['write_finished']=time.monotonic()
                try:
                    stage['concurrent_gateway_readers']=readers.finish()
                    assert all(entry['active_stopped']>=stage['write_finished'] for entry in stage['concurrent_gateway_readers']),'readers stopped before write completion'
                finally:
                    if process.poll() is None:
                        process.terminate()
                        try:process.wait(timeout=5)
                        except subprocess.TimeoutExpired:process.kill();process.wait(timeout=5)
            emitted=stage['write_finished'];stage['emission_seconds']=emitted-clock;stage['actual_execs_per_second']=total/(emitted-clock)
            archived=set();delivered=None;deadline=emitted+120;query_errors={};timely=False;drained=False;gateway=None;gateway_pages=[];gateway_errors={}
            gateway_fetch=reader_for(team.client,team.assignment)
            while time.monotonic()<deadline:
                archived=committed_sequences(observed.files/team.topology,marker,total)
                result=query_loki_once(lambda timeout:loki_sequences(stack,team.topology,marker,total,started,timeout),deadline)
                if result['error']:query_errors[result['error']]=query_errors.get(result['error'],0)+1
                if result['sequences'] is not None:delivered=result['sequences']
                timely=result['timely']
                if len(archived)==total and delivered is not None and len(delivered)==total and timely and time.monotonic()<deadline:
                    try:
                        gateway=traverse(gateway_fetch,team.assignment,team.topology,started,time.time_ns(),lambda event:marker_sequence(event,marker,total),gateway_pages,deadline=deadline)
                    except (TimeoutError,urllib.error.URLError) as error:
                        label=reason(error);gateway_errors[label]=gateway_errors.get(label,0)+1
                        if isinstance(error,urllib.error.HTTPError) and error.code not in (409,429,502,503,504):raise
                    drained=gateway==archived==delivered and time.monotonic()<deadline
                samples.append({'elapsed':time.monotonic()-clock,**capture_metrics(stack)})
                if drained:break
                time.sleep(max(0,min(2,deadline-time.monotonic())))
            stage.update(gateway_delivered=len(gateway) if gateway is not None else None,gateway_pages=gateway_pages,gateway_query_errors=gateway_errors,gateway_page_summary=summarize(gateway_pages))
            after=loss_counters(stack);deltas={key:after[key]-before[key] for key in before}
            assert all(v>=0 for v in deltas.values()),'sensor loss counters reset; evidence inconclusive'
            stage.update(archived=len(archived),loki_delivered=len(delivered) if delivered is not None else None,loki_query_errors=query_errors,loki_authoritative_read=delivered is not None,loki_read_within_deadline=timely,drain_seconds=time.monotonic()-emitted,sensor_loss_delta=deltas,committed_delta=capture_metrics(stack)['cyberfield_observation_committed_events_total']-initial['cyberfield_observation_committed_events_total'])
            stage['concurrent_gateway_verified']=all(entry['traversals']>0 and not entry['failures'] for entry in stage['concurrent_gateway_readers'])
            stage['verified']=classify_stage(total,len(archived),sum(deltas.values()),drained) and all(v>=0 for v in deltas.values()) and stage['concurrent_gateway_verified']
            report['highest_verified_actual_execs_per_second']=max((s['actual_execs_per_second'] for s in report['stages'] if s.get('verified') and s['requested_execs_per_second']>0 and not s.get('recovery',False)),default=None)
            output.write_text(json.dumps(report,indent=2))
            if stage_required(discovery,rate,recovery):
                assert stage['verified'],'required pressure stage incomplete; see bounded aggregate report'
        finish_report(report)
        assert not report['inconclusive'],'query evidence inconclusive; cannot qualify capacity discovery'
    finally:
        output.write_text(json.dumps(report,indent=2))
