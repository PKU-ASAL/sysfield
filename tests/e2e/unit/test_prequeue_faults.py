import json
from tests.e2e.support.prequeue_faults import exact_probe_event

def test_delayed_shell_arguments_do_not_prove_marker_execution(tmp_path):
    d=tmp_path/'cf-test';d.mkdir();p=d/'events-00000000000000000001.jsonl'
    shell={'process_exec':{'process':{'binary':'/bin/sh','arguments':'sleep 12; /bin/true probe'}}}
    p.write_text(json.dumps(shell)+'\n')
    assert exact_probe_event(tmp_path,'cf-test','probe','process_exec') is None
    actual={'process_exec':{'process':{'binary':'/bin/true','arguments':'probe'}}}
    with p.open('a') as f:f.write(json.dumps(actual)+'\n')
    # Physically present but not yet committed is insufficient.
    assert exact_probe_event(tmp_path,'cf-test','probe','process_exec') is None
    (d/'manifest.json').write_text(json.dumps({'version':1,'segments':[{'sequence':1,'file':p.name,'bytes':p.stat().st_size}]}))
    assert exact_probe_event(tmp_path,'cf-test','probe','process_exec')==actual
