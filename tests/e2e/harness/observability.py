"""Real observation probes; observations must match a fresh marker and topology."""
from __future__ import annotations
import json
from pathlib import Path
import re
import secrets
import subprocess
import time
import urllib.parse
import urllib.request
import yaml
from .wait import wait_until

OBSERVABILITY_PROFILES = ('access', 'observe')
POLICY_FILE = Path(__file__).resolve().parents[3] / 'deploy/config/tetragon/tracingpolicy.yaml'


def configured_policy_names():
    names = [item.get('metadata', {}).get('name') for item in yaml.safe_load_all(POLICY_FILE.read_text())
             if isinstance(item, dict) and item.get('kind') == 'TracingPolicy']
    if not names or any(not isinstance(name, str) or not name for name in names) or len(set(names)) != len(names):
        raise AssertionError('configured tracing policies require distinct names')
    return names


def policies_enabled(output, names):
    try:
        result = json.loads(output)
    except (ValueError, TypeError):
        return False
    policies = result.get('policies') if isinstance(result, dict) else None
    if not isinstance(policies, list) or not names:
        return False
    for name in names:
        matches = [item for item in policies if isinstance(item, dict) and item.get('name') == name]
        if len(matches) != 1 or matches[0].get('enabled') is not True or matches[0].get('error') not in (None, '', '<nil>'):
            return False
    return True



def event_matches(event, marker, kind, function=None):
    payload=event.get(kind)
    if not isinstance(payload,dict) or marker not in json.dumps(payload): return False
    if function and payload.get('function_name')!=function: return False
    if function=='security_file_open':
        return any(marker in arg.get('file_arg',{}).get('path','') for arg in payload.get('args',[]))
    if function=='tcp_connect':
        return any(arg.get('sock_arg',{}).get('dport')==8080 for arg in payload.get('args',[]))
    return True


def find_file_event(root: Path, topology: str, marker: str, kind: str, function: str | None = None):
    if Path(topology).name!=topology:
        raise ValueError('invalid topology')
    for path in sorted((root/topology).glob('events*.jsonl')):
        with path.open() as stream:
            for line in stream:
                if marker not in line: continue
                try: event=json.loads(line)
                except json.JSONDecodeError: continue
                if event_matches(event,marker,kind,function): return event
    return None


def has_loki_event(payload,topology,marker,*,kind=None,function=None):
    if payload.get('status')!='success': return False
    for result in payload.get('data',{}).get('result',[]):
        if result.get('stream',{}).get('topology')!=topology: continue
        for _,line in result.get('values',[]):
            if marker not in line: continue
            if kind is None: return True
            try: event=json.loads(line)
            except json.JSONDecodeError: continue
            if event_matches(event,marker,kind,function): return True
    return False


def scoped_response(payload,topology,forbidden_marker):
    return payload.get('status')=='success' and all(
        result.get('stream',{}).get('topology')==topology and
        all(forbidden_marker not in line for _,line in result.get('values',[]))
        for result in payload.get('data',{}).get('result',[]))


def process_metric(text,topology):
    for line in text.splitlines():
        match=re.fullmatch(r'process_alive\{([^}]+)\}\s+([01])(?:\.0)?',line)
        if not match: continue
        labels=dict(re.findall(r'(\w+)="([^"]*)"',match.group(1)))
        if labels.get('topology')==topology and labels.get('service')=='observability-probe':
            return int(match.group(2))
    return None


def get_text(url):
    with urllib.request.urlopen(url,timeout=5) as response:
        return response.read().decode()


def docker(*args,check=True):
    return subprocess.run(['docker',*args],check=check,capture_output=True,text=True,timeout=30)


def service_id(stack,service):
    ids=stack._compose('ps','-q',service,capture_output=True).stdout.split()
    if len(ids)!=1: raise AssertionError(f'{service}: expected one running container')
    return ids[0]


def topology_container(topology):
    ids=docker('ps','-q','--filter','label=sysbox.topology='+topology).stdout.split()
    if len(ids)!=1: raise AssertionError('expected one node in test topology')
    return ids[0]


def emit_probe(container, marker=None):
    marker=marker or 'cfobs-'+secrets.token_hex(8)
    if not re.fullmatch(r'[A-Za-z0-9_-]{1,128}', marker):
        raise ValueError('invalid controlled observation marker')
    started=time.time_ns()
    # Controlled marker only, no flag access. curl's arguments carry the marker
    # into the tcp_connect event; cat's file argument identifies the file hook.
    docker('exec',container,'sh','-c',f'mkdir -p /etc/ssh; printf probe > /etc/ssh/{marker}; cat /etc/ssh/{marker}; rm -f /etc/ssh/{marker}; curl -fsS -o /dev/null http://127.0.0.1:8080/?{marker}')
    return marker,started


def gateway_events(client,assignment,started,kind='process_exec',**extra):
    query={'start':str(started),'end':str(time.time_ns()),'limit':'200','event_type':kind,**extra}
    merged={'status':'success','data':{'resultType':'streams','result':[]}}
    for _ in range(512):
        payload=client.get(f'/v1/assignments/{assignment}/observations/stream?'+urllib.parse.urlencode(query))
        assert payload.get('status')=='success' and isinstance(payload.get('data',{}).get('result'),list)
        merged['data']['result'].extend(payload['data']['result'])
        page=payload.get('pagination')
        assert isinstance(page,dict) and type(page.get('has_more')) is bool
        if not page['has_more']:return merged
        assert page.get('next_cursor')
        query={'cursor':page['next_cursor'],'event_type':kind}
    raise AssertionError('observation pagination exceeded harness page budget')


def wait_sensor(stack):
    cid=service_id(stack,'tetragon')
    expected_policies=configured_policy_names()
    def ready():
        # Cold BPF policy loading can precede gRPC availability. Bound the
        # in-container CLI too: killing only docker's client can leave its
        # exec process waiting indefinitely. A timeout is never readiness.
        try:
            status=docker('exec',cid,'timeout','5s','tetra','--timeout','3s','status',check=False)
            if status.returncode != 0:
                return False
            policy=docker('exec',cid,'timeout','5s','tetra','--timeout','3s','tracingpolicy','list','-o','json',check=False)
        except subprocess.TimeoutExpired:
            return False
        return policy.returncode==0 and policies_enabled(policy.stdout, expected_policies)
    wait_until('Tetragon health and enabled tracing policy',ready,timeout=300)
    wait_until('Loki ready',lambda:'ready' in get_text(f"http://127.0.0.1:{stack.ports['loki']}/ready"))
    wait_until('Prometheus ready',lambda:bool(get_text(f"http://127.0.0.1:{stack.ports['prometheus']}/-/ready")))
    wait_until('process exporter ready',lambda:bool(get_text(f"http://127.0.0.1:{stack.ports['process_exporter']}/metrics")))


def raw_marker_seen(stack,marker,emit,*,timeout=45):
    """Witness an excluded container's event upstream, without saving host events."""
    import os
    import selectors
    process=subprocess.Popen(['docker','exec',service_id(stack,'tetragon'),'tetra','getevents','-o','json','--processes',marker],
                             stdout=subprocess.PIPE,stderr=subprocess.DEVNULL)
    selector=selectors.DefaultSelector()
    selector.register(process.stdout,selectors.EVENT_READ)
    deadline=time.monotonic()+timeout
    next_emit=0.0
    buffer=b''
    try:
        while time.monotonic()<deadline:
            if time.monotonic()>=next_emit:
                emit()
                next_emit=time.monotonic()+1
            for _,_ in selector.select(0.25):
                chunk=os.read(process.stdout.fileno(),65536)
                if not chunk: raise AssertionError('raw Tetragon subscription ended')
                buffer+=chunk
                while b'\n' in buffer:
                    line,buffer=buffer.split(b'\n',1)
                    if marker.encode() in line:
                        return json.loads(line)
        raise AssertionError('Tetragon did not witness the exclusion control marker')
    finally:
        selector.close()
        process.terminate()
        try: process.communicate(timeout=5)
        except subprocess.TimeoutExpired:
            process.kill();process.communicate()
