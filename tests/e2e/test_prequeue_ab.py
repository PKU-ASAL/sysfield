"""Paired source A/B evidence; run each variant only in the private daemon."""
import http.client
import json
import os
import re
import secrets
import socket
import subprocess
import time
import pytest
from tests.e2e.test_observability import observed
from tests.e2e.test_capture_pressure import private_capture_daemon, committed_sequences, marker_sequence, workload_script, capture_metrics, loss_counters, loki_sequences, query_loki_once
from tests.e2e.test_prequeue_filter import gate_metrics
from tests.e2e.harness.observability import docker, service_id, wait_until
from tests.e2e.harness.capture_readers import reader_for, traverse, reason

pytestmark=pytest.mark.skipif(os.environ.get('E2E_SOAK')!='1',reason='private daemon only')


@pytest.fixture(scope='module',autouse=True)
def require_private_ab(private_capture_daemon):
    assert os.environ.get('E2E_PREQUEUE_VARIANT') in ('before','after'),'explicit before/after variant required'


class DockerSocket(http.client.HTTPConnection):
    def connect(self):
        self.sock=socket.socket(socket.AF_UNIX,socket.SOCK_STREAM)
        self.sock.settimeout(self.timeout)
        self.sock.connect('/var/run/docker.sock')


def sensor_stats(container):
    assert re.fullmatch(r'[a-f0-9]{12,64}',container)
    connection=DockerSocket('docker',timeout=5)
    try:
        connection.request('GET',f'/containers/{container}/stats?stream=false&one-shot=true')
        response=connection.getresponse();assert response.status==200
        data=response.read((1<<20)+1);assert len(data)<=1<<20
        value=json.loads(data)
        cpu=value['cpu_stats']['cpu_usage']['total_usage'];memory=value['memory_stats']['usage']
        assert type(cpu) is int and cpu>=0 and type(memory) is int and memory>=0
        return {'cpu':cpu,'memory':memory,'monotonic':time.monotonic()}
    finally:connection.close()


def stats_summary(samples,elapsed):
    if len(samples)>=2 and all('monotonic' in s for s in samples):elapsed=samples[-1]['monotonic']-samples[0]['monotonic']
    if len(samples)<2 or elapsed<=0 or any(b['cpu']<a['cpu'] for a,b in zip(samples,samples[1:])):raise ValueError('sensor stats reset or missing')
    seconds=(samples[-1]['cpu']-samples[0]['cpu'])/1e9
    return {'sensor_window_seconds':elapsed,'sensor_sample_start':samples[0].get('monotonic'),'sensor_sample_end':samples[-1].get('monotonic'),'cpu_seconds':seconds,'average_cpu_cores':seconds/elapsed,'sampled_memory_peak_bytes':max(s['memory'] for s in samples),'samples':len(samples)}


def treatment_confirmed(variant,mode,samples,excluded_delta):
    if variant=='before':return True
    counts=[s.get('excluded') for s in samples]
    counters_valid=all(value is not None for value in counts) and all(b>=a for a,b in zip(counts,counts[1:]))
    return bool(samples) and all(s.get('available')==1 for s in samples) and counters_valid and (mode!='noisy' or excluded_delta is not None and excluded_delta>0)


def noise_script(marker):
    if not re.fullmatch(r'cfnoise-[a-f0-9]+',marker):raise ValueError('invalid noise marker')
    return f'i=1; while [ "$i" -le 10000 ]; do /bin/true "{marker}-$i" || exit 1; if [ $((i % 30)) -eq 0 ]; then sleep 0.1; fi; i=$((i+1)); done; printf "%s\\n" "$((i-1))"'


def unrelated_absent(root,marker):
    needle=marker.encode()
    for path in root.glob('*/events*.jsonl'):
        with path.open('rb') as stream:
            tail=b''
            while chunk:=stream.read(1<<20):
                data=tail+chunk
                if needle in data:return False
                tail=data[-len(needle):]
    return True


def test_owned_integrity_under_unrelated_noise_ab(observed):
    variant=os.environ['E2E_PREQUEUE_VARIANT'];stack=observed.stack;team=observed.teams[0]
    sensor=service_id(stack,'tetragon');web=service_id(stack,'web')
    report={'variant':variant,'stages':[],'complete':False,'scope':'single private run; source CPU delta includes background, not a universal performance claim'}
    output=stack.artifact_dir/'prequeue-ab.json';excluded='cyberfield_observation_prequeue_decisions_total{decision="excluded"}'
    try:
        if variant=='after':wait_until('prequeue inventory ready',lambda:gate_metrics(stack).get('cyberfield_observation_prequeue_gate_available')==1,timeout=60)
        for mode in ('quiet','noisy'):
            stage={'mode':mode,'owned_expected':300,'noise_expected':10000 if mode=='noisy' else 0,'errors':[]};report['stages'].append(stage)
            marker='cfpressure-'+secrets.token_hex(8);noise='cfnoise-'+secrets.token_hex(8)
            jobs=[];samples=[];capture=[];gate_samples=[];started=time.time_ns();clock=time.monotonic();before_loss=loss_counters(stack);before_gate=gate_metrics(stack)
            gate_samples.append({'elapsed':time.monotonic()-clock,'available':before_gate.get('cyberfield_observation_prequeue_gate_available'),'excluded':before_gate.get(excluded)})
            try:
                if variant=='after':assert before_gate.get('cyberfield_observation_prequeue_gate_available')==1
                samples.append(sensor_stats(sensor))
                commands=[(team.container,workload_script(marker,300,10),300)]
                if mode=='noisy':commands.append((web,noise_script(noise),10000))
                for container,script,count in commands:jobs.append((subprocess.Popen(['docker','exec',container,'timeout','85','sh','-c',script],stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,text=True),count))
                while any(job.poll() is None for job,_ in jobs):
                    assert time.monotonic()-clock<90,'workload runtime exceeded'
                    capture.append({'elapsed':time.monotonic()-clock,**capture_metrics(stack)})
                    current_gate=gate_metrics(stack);gate_samples.append({'elapsed':time.monotonic()-clock,'available':current_gate.get('cyberfield_observation_prequeue_gate_available'),'excluded':current_gate.get(excluded)})
                    samples.append(sensor_stats(sensor));time.sleep(5)
                for job,count in jobs:
                    stdout,_=job.communicate(timeout=5);assert job.returncode==0 and stdout.strip()==str(count),'workload count unconfirmed'
                elapsed=time.monotonic()-clock;samples.append(sensor_stats(sensor));stage.update(stats_summary(samples,elapsed));stage['workload_seconds']=elapsed;stage['capture_samples']=capture
                deadline=time.monotonic()+120;archived=set();loki=None;gateway=None;drained=False;query_errors={};pages=[];fetch=reader_for(team.client,team.assignment)
                while time.monotonic()<deadline:
                    archived=committed_sequences(observed.files/team.topology,marker,300)
                    result=query_loki_once(lambda timeout:loki_sequences(stack,team.topology,marker,300,started,timeout),deadline)
                    if result['error']:query_errors[result['error']]=query_errors.get(result['error'],0)+1
                    if result['sequences'] is not None:loki=result['sequences']
                    if len(archived)==300 and loki==archived and result['timely']:
                        try:gateway=traverse(fetch,team.assignment,team.topology,started,time.time_ns(),lambda event:marker_sequence(event,marker,300),pages,deadline=deadline)
                        except Exception as error:query_errors[reason(error)]=query_errors.get(reason(error),0)+1
                        if gateway==archived and time.monotonic()<deadline:
                            drained=True
                            break
                    time.sleep(max(0,min(2,deadline-time.monotonic())))
                after_loss=loss_counters(stack);deltas={name:after_loss[name]-before_loss[name] for name in before_loss};assert all(v>=0 for v in deltas.values()),'loss counter reset'
                after_gate=gate_metrics(stack)
                gate_samples.append({'elapsed':time.monotonic()-clock,'available':after_gate.get('cyberfield_observation_prequeue_gate_available'),'excluded':after_gate.get(excluded)})
                stage.update(archived=len(archived),loki=len(loki) if loki is not None else None,gateway=len(gateway) if gateway is not None else None,loss_delta=deltas,query_errors=query_errors,gate_excluded_delta=after_gate[excluded]-before_gate[excluded] if excluded in before_gate and excluded in after_gate else None,gate_available=after_gate.get('cyberfield_observation_prequeue_gate_available'),capture_samples=capture)
                stage['verified']=len(archived)==300 and gateway==loki==archived and drained and not any(deltas.values()) and not query_errors
                # Persist no unrelated event payloads; test only marker presence.
                stage['unrelated_absent']=unrelated_absent(observed.files,noise)
                stage['treatment_confirmed']=treatment_confirmed(variant,mode,gate_samples,stage['gate_excluded_delta'])
                stage['treatment_status']='confirmed' if stage['treatment_confirmed'] else 'treatment_unconfirmed'
                stage['cpu_comparison_eligible']=stage['treatment_confirmed']
                stage['gate_samples']=gate_samples
                stage['verified']=stage['verified'] and stage['unrelated_absent'] and stage['treatment_confirmed']
            except Exception as error:
                stage['errors'].append(reason(error));stage['verified']=False
            finally:
                for job,_ in jobs:
                    if job.poll() is None:
                        job.terminate()
                        try:job.wait(timeout=5)
                        except subprocess.TimeoutExpired:job.kill();job.wait(timeout=5)
                output.write_text(json.dumps(report,indent=2))
        report['complete']=True;report['all_verified']=all(s['verified'] for s in report['stages'])
        assert report['all_verified'],'A/B integrity failed; preserve stage evidence'
    finally:output.write_text(json.dumps(report,indent=2))
