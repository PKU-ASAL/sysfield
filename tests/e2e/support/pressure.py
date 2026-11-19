"""Shared private-daemon capture-pressure fixture and helpers."""
from __future__ import annotations

import json
import os
from pathlib import Path
import re
import time
import urllib.error
import urllib.parse
import urllib.request

import pytest

from tests.e2e.harness.capture_readers import ConcurrentReaders, reader_for, traverse, summarize, reason
from tests.e2e.harness.observability import docker, service_id, get_text
from tests.e2e.support.soak import verify_proof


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
    source_names={'sysfield_observation_capture_available','sysfield_observation_committed_events_total','sysfield_observation_last_commit_lag_seconds','sysfield_observation_archive_bytes'}
    replay_names={'sysfield_observation_replay_pending_files','sysfield_observation_replay_pending_bytes','sysfield_observation_replay_last_success_timestamp_seconds','sysfield_observation_replay_errors_total'}
    values={}
    for endpoint,names in [('metrics',source_names),('replay-metrics',replay_names)]:
        text=docker('exec',container,'wget','-qO-',f'http://127.0.0.1:39893/{endpoint}').stdout
        observed={}
        for line in text.splitlines():
            parts=line.split()
            if len(parts)==2 and parts[0] in names:observed[parts[0]]=float(parts[1])
        assert names<=observed.keys(),f'{endpoint} diagnostics unavailable'
        values.update(observed)
    assert values['sysfield_observation_capture_available']==1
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
