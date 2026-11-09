from pathlib import Path
import importlib
import json
import pytest

ROOT=Path(__file__).resolve().parents[3]


def helper():
    assert (ROOT/'tests/e2e/harness/observability.py').exists(), 'observability harness is missing'
    return importlib.import_module('tests.e2e.harness.observability')


def test_file_evidence_requires_exact_topology_and_event_kind(tmp_path):
    obs=helper();root=tmp_path/'observations';own=root/'cf-own';other=root/'cf-other'
    own.mkdir(parents=True);other.mkdir()
    event={'process_exec':{'process':{'arguments':'unique-marker'}}}
    (other/'events.jsonl').write_text(json.dumps(event)+'\n')
    assert obs.find_file_event(root,'cf-own','unique-marker','process_exec') is None
    (own/'events-archived.jsonl').write_text(json.dumps(event)+'\n')
    assert obs.find_file_event(root,'cf-own','unique-marker','process_exec')==event
    assert obs.find_file_event(root,'cf-own','unique-marker','process_exit') is None


def test_partial_jsonl_tail_is_retried(tmp_path):
    obs=helper();own=tmp_path/'cf-own';own.mkdir()
    (own/'events.jsonl').write_text('{"process_exec":')
    assert obs.find_file_event(tmp_path,'cf-own','marker','process_exec') is None


def test_loki_evidence_needs_matching_topology_and_marker():
    obs=helper()
    response={'status':'success','data':{'result':[{'stream':{'topology':'cf-other'},'values':[['1','unique-marker']]}]}}
    assert not obs.has_loki_event(response,'cf-own','unique-marker')
    response['data']['result'][0]['stream']['topology']='cf-own'
    assert obs.has_loki_event(response,'cf-own','unique-marker')


def test_retry_timeout_is_a_failure_not_a_skip():
    obs=helper()
    with pytest.raises(AssertionError,match='never ready'):
        obs.wait_until('never ready',lambda:False,timeout=0,interval=0)


def test_metric_match_does_not_accept_another_topology():
    obs=helper()
    metrics='process_alive{topology="cf-other",node="web",service="observability-probe"} 1\n'
    assert obs.process_metric(metrics,'cf-own') is None
    assert obs.process_metric(metrics.replace('cf-other','cf-own'),'cf-own')==1


def test_foreign_stream_cannot_hide_behind_its_own_label():
    obs=helper();assert hasattr(obs,'scoped_response')
    leaked={'status':'success','data':{'result':[{'stream':{'topology':'cf-other'},'values':[['1','foreign-marker']]}]}}
    assert not obs.scoped_response(leaked,'cf-own','foreign-marker')


def test_gateway_kprobe_requires_the_specific_function():
    obs=helper()
    event={'process_kprobe':{'function_name':'security_file_open','process':{'arguments':'marker'},'args':[{'file_arg':{'path':'/tmp/marker'}}]}}
    response={'status':'success','data':{'result':[{'stream':{'topology':'cf-own'},'values':[['1',json.dumps(event)]]}]}}
    assert not obs.has_loki_event(response,'cf-own','marker',kind='process_kprobe',function='tcp_connect')
    assert obs.has_loki_event(response,'cf-own','marker',kind='process_kprobe',function='security_file_open')


def test_tcp_probe_requires_the_expected_destination_port():
    obs=helper()
    event={'process_kprobe':{'function_name':'tcp_connect','process':{'arguments':'marker'},'args':[{'sock_arg':{'dport':8081}}]}}
    assert not obs.event_matches(event,'marker','process_kprobe','tcp_connect')
    event['process_kprobe']['args'][0]['sock_arg']['dport']=8080
    assert obs.event_matches(event,'marker','process_kprobe','tcp_connect')


def test_gateway_follows_cursor_without_reusing_time_range():
    calls=[]
    class Client:
        def get(self,path):
            calls.append(path)
            return {'status':'success','data':{'resultType':'streams','result':[{'stream':{'topology':'cf-own'},'values':[['1',str(len(calls))]]}]},'pagination':{'has_more':len(calls)==1,'next_cursor':'signed'}}
    payload=helper().gateway_events(Client(),'assignment',1)
    assert len(payload['data']['result'])==2
    assert 'limit=200' in calls[0]
    assert 'cursor=signed' in calls[1] and 'start=' not in calls[1] and 'event_type=process_exec' in calls[1]


def test_sensor_startup_timeout_is_retried_without_claiming_readiness(monkeypatch):
    import subprocess
    from types import SimpleNamespace
    obs = helper()
    monkeypatch.setattr(obs, 'service_id', lambda *args: 'sensor')
    monkeypatch.setattr(obs, 'configured_policy_names', lambda: ['configured-policy'])
    calls = []
    attempt = 0

    def probe(*args, **kwargs):
        nonlocal attempt
        calls.append(args)
        if 'status' in args:
            attempt += 1
            if attempt == 1:
                raise subprocess.TimeoutExpired(['docker', 'exec'], 10)
            if attempt == 2:
                return SimpleNamespace(returncode=124, stdout='')
        return SimpleNamespace(returncode=0, stdout=json.dumps({'policies': [{'name': 'configured-policy', 'enabled': True}]}))

    def wait(description, predicate, **kwargs):
        if description.startswith('Tetragon'):
            assert not predicate()
            assert not predicate()
            assert predicate()
            assert kwargs['timeout'] == 300
        else:
            assert predicate()

    monkeypatch.setattr(obs, 'docker', probe)
    monkeypatch.setattr(obs, 'wait_until', wait)
    monkeypatch.setattr(obs, 'get_text', lambda *args: 'ready')
    obs.wait_sensor(SimpleNamespace(ports={'loki': 1, 'prometheus': 2, 'process_exporter': 3}))
    assert len([args for args in calls if 'tracingpolicy' in args]) == 1
    assert all('timeout' in args and '--timeout' in args for args in calls)


def test_policy_readiness_follows_manifest_not_mount_filename(tmp_path, monkeypatch):
    obs = helper()
    policy = tmp_path / 'unchanged-mount-name.yaml'
    policy.write_text('kind: TracingPolicy\nmetadata: {name: current-policy}\nspec: {}\n')
    monkeypatch.setattr(obs, 'POLICY_FILE', policy)
    assert obs.configured_policy_names() == ['current-policy']
    assert obs.policies_enabled(json.dumps({'policies': [{'name': 'current-policy', 'enabled': True}]}), ['current-policy'])
    assert not obs.policies_enabled(json.dumps({'policies': [{'name': 'current-policy', 'enabled': False}, {'name': 'other', 'enabled': True}]}), ['current-policy'])
    assert not obs.policies_enabled(json.dumps({'policies': [{'name': 'old-policy', 'enabled': True}]}), ['current-policy'])


def test_controlled_file_probe_uses_current_sensitive_scope(monkeypatch):
    obs = helper()
    calls = []
    monkeypatch.setattr(obs, 'docker', lambda *args: calls.append(args))
    obs.emit_probe('owned-node', 'controlled-marker')
    command = calls[0][-1]
    assert '/etc/ssh/controlled-marker' in command
    assert '/tmp/controlled-marker' not in command
    with pytest.raises(ValueError):
        obs.emit_probe('owned-node', 'untrusted;command')
    assert len(calls) == 1


def test_policy_readiness_accepts_actual_pinned_tetra_json_only():
    obs = helper()
    actual = {"policies": [{"id": "1", "name": "sysfield-security-sensitive-v1", "enabled": True, "error": "<nil>"}]}
    assert obs.policies_enabled(json.dumps(actual), ['sysfield-security-sensitive-v1'])
    actual['policies'][0]['enabled'] = False
    assert not obs.policies_enabled(json.dumps(actual), ['sysfield-security-sensitive-v1'])
    actual['policies'][0]['enabled'] = 'true'
    assert not obs.policies_enabled(json.dumps(actual), ['sysfield-security-sensitive-v1'])
    assert not obs.policies_enabled('not JSON', ['sysfield-security-sensitive-v1'])
