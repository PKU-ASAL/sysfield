from pathlib import Path
import json
import pytest
from tests.e2e.test_capture_pressure import marker_sequence, committed_sequences, classify_stage, workload_script


def test_sequence_requires_exact_subject_binary_and_marker():
    event={'process_exec':{'process':{'binary':'/bin/true','arguments':'cfpressure-abc-12'}}}
    assert marker_sequence(event,'cfpressure-abc',20)==12
    event['process_exec']['process']['arguments']='cfpressure-abc-120'
    assert marker_sequence(event,'cfpressure-abc',20) is None
    event['process_exec']['process']['binary']='/bin/sh'
    assert marker_sequence(event,'cfpressure-abc',200) is None


def test_uncommitted_tail_does_not_count(tmp_path):
    line=json.dumps({'process_exec':{'process':{'binary':'/bin/true','arguments':'cfpressure-abc-1'}}})+'\n'
    (tmp_path/'events-00000000000000000001.jsonl').write_text(line+line)
    (tmp_path/'manifest.json').write_text(json.dumps({'version':1,'segments':[{'file':'events-00000000000000000001.jsonl','bytes':len(line)}]}))
    assert committed_sequences(tmp_path,'cfpressure-abc',2)=={1}


def test_incomplete_or_lossy_stage_is_not_capacity():
    assert classify_stage(10,10,0,True)
    assert not classify_stage(10,9,0,True)
    assert not classify_stage(10,10,1,True)
    assert not classify_stage(10,10,0,False)
    with pytest.raises(ValueError):workload_script('bad;id',100,100)


def test_discovery_only_continues_known_high_rate_overload():
    from tests.e2e.test_capture_pressure import stage_required, finish_report
    assert stage_required(False,50,False)
    assert stage_required(True,10,False)
    assert stage_required(True,10,True)
    assert not stage_required(True,50,False)
    report={'stages':[{'verified':True,'requested_execs_per_second':10,'actual_execs_per_second':9.2,'recovery':False},{'verified':False,'requested_execs_per_second':50,'actual_execs_per_second':40,'recovery':False,'sensor_loss_delta':{'lost':1}},{'verified':True,'requested_execs_per_second':10,'actual_execs_per_second':9.8,'recovery':True}]}
    finish_report(report)
    assert report['complete'] and not report['all_stages_verified']
    assert report['capacity_boundary_found']
    assert report['highest_verified_actual_execs_per_second']==9.2


def test_query_retry_retains_unknown_and_requires_timely_authoritative_count():
    from tests.e2e.test_capture_pressure import query_loki_once
    clock=[0.0];attempts=[0]
    def fetch(timeout):
        attempts[0]+=1
        if attempts[0]==1:raise TimeoutError()
        return {1,2}
    result=query_loki_once(fetch,5,lambda:clock[0])
    assert result['sequences'] is None and result['error']=='TimeoutError'
    result=query_loki_once(fetch,5,lambda:clock[0])
    assert result['sequences']=={1,2} and result['timely']
    def late(timeout):clock[0]=6;return {1,2}
    assert not query_loki_once(late,5,lambda:clock[0])['timely']


def test_query_permanent_failure_is_not_capacity_evidence():
    from tests.e2e.test_capture_pressure import query_loki_once
    from urllib.error import HTTPError
    def denied(timeout):raise HTTPError('http://fixture',403,'private',{},None)
    with pytest.raises(HTTPError):query_loki_once(denied,5,lambda:0)
    def limited(timeout):raise HTTPError('http://fixture',429,'private',{},None)
    result=query_loki_once(limited,5,lambda:0)
    assert result['sequences'] is None and result['error']=='HTTP429'


def test_unknown_loki_is_not_confirmed_capacity_boundary_or_success():
    from tests.e2e.test_capture_pressure import finish_report, stage_outcome
    unknown={'verified':False,'expected':100,'archived':100,'loki_delivered':None,'loki_read_within_deadline':False,'sensor_loss_delta':{'lost':0},'requested_execs_per_second':50,'actual_execs_per_second':45,'recovery':False}
    assert stage_outcome(unknown)=='inconclusive'
    report={'stages':[{'verified':True,'requested_execs_per_second':10,'actual_execs_per_second':9,'recovery':False},unknown]}
    finish_report(report)
    assert report['measurements_complete'] and not report['complete']
    assert report['inconclusive'] and not report['capacity_boundary_found']
    assert report['highest_verified_actual_execs_per_second']==9
    assert stage_outcome({**unknown,'sensor_loss_delta':{'lost':4}})=='confirmed_overload'


def test_malformed_loki_success_is_not_authoritative_empty():
    from tests.e2e.test_capture_pressure import parse_loki_sequences
    for payload in [{'status':'success'},{'status':'success','data':{'resultType':'matrix','result':[]}}, {'status':'success','data':{'resultType':'streams','result':[{'stream':{},'values':[]}]}}]:
        with pytest.raises(ValueError):parse_loki_sequences(payload,'cf-owned','cfpressure-abc',5)
    assert parse_loki_sequences({'status':'success','data':{'resultType':'streams','result':[]}},'cf-owned','cfpressure-abc',5)==set()


def test_complete_timely_counts_without_drain_proof_are_not_overload():
    from tests.e2e.test_capture_pressure import stage_outcome
    stage={'verified':False,'expected':100,'archived':100,'loki_delivered':100,'loki_read_within_deadline':True,'sensor_loss_delta':{'lost':0}}
    assert stage_outcome(stage)=='inconclusive'
    assert stage_outcome({**stage,'loki_delivered':99})=='confirmed_overload'


def test_capture_diagnostics_read_source_and_replay_endpoints(monkeypatch):
    from types import SimpleNamespace
    from tests.e2e import test_capture_pressure as pressure
    calls=[]
    source={'cyberfield_observation_capture_available':1,'cyberfield_observation_committed_events_total':10,'cyberfield_observation_last_commit_lag_seconds':.2,'cyberfield_observation_archive_bytes':200}
    replay={'cyberfield_observation_replay_pending_files':1,'cyberfield_observation_replay_pending_bytes':20,'cyberfield_observation_replay_last_success_timestamp_seconds':100,'cyberfield_observation_replay_errors_total':0}
    monkeypatch.setattr(pressure,'service_id',lambda *args:'owned-observer')
    def docker(*args):
        calls.append(args[-1]);values=replay if args[-1].endswith('/replay-metrics') else source
        return SimpleNamespace(stdout='\n'.join(f'{name} {value}' for name,value in values.items()))
    monkeypatch.setattr(pressure,'docker',docker)
    result=pressure.capture_metrics(object())
    assert result==source|replay
    assert calls==['http://127.0.0.1:39893/metrics','http://127.0.0.1:39893/replay-metrics']
    replay.clear()
    with pytest.raises(AssertionError):pressure.capture_metrics(object())
