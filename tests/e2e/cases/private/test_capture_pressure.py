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
from tests.e2e.support.observability import observed  # shared real owned-node fixture
from tests.e2e.support.soak import verify_proof
from tests.e2e.harness.capture_readers import ConcurrentReaders, reader_for, traverse, summarize, reason
from tests.e2e.harness.observability import docker, service_id, get_text
from tests.e2e.support.pressure import (
    capture_metrics,
    classify_stage,
    committed_sequences,
    finish_report,
    loki_sequences,
    loss_counters,
    marker_sequence,
    parse_loki_sequences,
    private_capture_daemon,
    query_loki_once,
    stage_outcome,
    stage_required,
    workload_script,
)

pytestmark=pytest.mark.skipif(os.environ.get('E2E_SOAK')!='1',reason='private capture pressure only')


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
            stage.update(archived=len(archived),loki_delivered=len(delivered) if delivered is not None else None,loki_query_errors=query_errors,loki_authoritative_read=delivered is not None,loki_read_within_deadline=timely,drain_seconds=time.monotonic()-emitted,sensor_loss_delta=deltas,committed_delta=capture_metrics(stack)['sysfield_observation_committed_events_total']-initial['sysfield_observation_committed_events_total'])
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
