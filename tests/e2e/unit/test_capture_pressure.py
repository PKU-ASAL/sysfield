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
