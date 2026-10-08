"""Only after variant: identity failure and fresh resource lifecycle controls."""
import json,os,secrets,signal,subprocess,time,urllib.request
from pathlib import Path
import pytest
from tests.e2e.test_observability import observed
from tests.e2e.test_capture_pressure import private_capture_daemon
from tests.e2e.harness.observability import docker,service_id,wait_until,find_file_event,gateway_events,has_loki_event
pytestmark=pytest.mark.skipif(os.environ.get('E2E_PREQUEUE_VARIANT')!='after',reason='after-only gate fault acceptance')


def source_url(stack):
    cid=service_id(stack,'tetragon');r=json.loads(docker('inspect',cid).stdout)[0]
    addresses=[x['IPAddress'] for x in r['NetworkSettings']['Networks'].values() if x['IPAddress']]
    assert len(addresses)==1
    return 'http://'+addresses[0]+':2113/metrics'


def gate_value(url):
    with urllib.request.urlopen(url,timeout=2) as response:body=response.read(1<<20).decode()
    return next(float(x.split()[1]) for x in body.splitlines() if x.startswith('cyberfield_observation_prequeue_gate_available '))


def exact_probe_event(root,topology,marker,kind):
    # Shell argv also contains the delayed marker. Only the actual /bin/true
    # event proves execution after dockerd was stopped.
    directory=root/topology
    manifest_path=directory/'manifest.json'
    if not manifest_path.exists():return None
    manifest=json.loads(manifest_path.read_text());assert manifest['version']==1
    descriptor=os.open(directory,os.O_RDONLY|os.O_DIRECTORY)
    try:os.fsync(descriptor)
    finally:os.close(descriptor)
    for segment in manifest['segments']:
        name=segment['file'];assert name==f"events-{segment['sequence']:020d}.jsonl"
        remaining=segment['bytes'];assert type(remaining) is int and remaining>=0
        with (directory/name).open('rb') as stream:
            while remaining:
                line=stream.readline(min(remaining,64<<20)+1)
                assert line.endswith(b'\n') and len(line)<=remaining
                remaining-=len(line)
                if marker.encode() not in line:continue
                event=json.loads(line);process=event.get(kind,{}).get('process',{})
                if process.get('binary')=='/bin/true' and process.get('arguments','').strip()==marker:return event
    return None


def exact_gateway_event(client,assignment,topology,started,marker):
    data=gateway_events(client,assignment,started)
    for stream in data['data']['result']:
        if stream['stream'].get('topology')!=topology:continue
        for _,line in stream['values']:
            process=json.loads(line).get('process_exec',{}).get('process',{})
            if process.get('binary')=='/bin/true' and process.get('arguments','').strip()==marker:return True
    return False


def test_inventory_outage_recovers_owned_events(observed):
    # Private-daemon identity checks precede any signal. The test process and
    # dockerd live inside the labelled runner, never the host PID namespace.
    proof=json.loads(Path(os.environ['E2E_SOAK_PROOF']).read_text())
    assert os.readlink('/proc/self/ns/net')==proof['inner_netns']!=proof['outer_netns']
    assert docker('info','--format','{{.ID}}').stdout.strip()==proof['inner_daemon']!=proof['outer_daemon']
    pids=[]
    for item in Path('/proc').iterdir():
        if not item.name.isdigit():continue
        try:command=(item/'comm').read_text().strip()
        except OSError:continue
        if command=='dockerd':pids.append(int(item.name))
    assert len(pids)==1 and pids[0]!=1
    team=observed.teams[0];url=source_url(observed.stack)
    wait_until('gate ready before inventory outage',lambda:gate_value(url)==1,timeout=60)
    marker='cf-inventory-'+secrets.token_hex(8);started=time.time_ns()
    init_pid=int(docker('inspect',team.container,'--format','{{.State.Pid}}').stdout.strip())
    done=Path('/proc',str(init_pid),'root','tmp',marker+'-done')
    docker('exec','-d',team.container,'sh','-c','sleep 12; /bin/true '+marker+' && touch /tmp/'+marker+'-done')
    paused=False;began=time.monotonic()
    # A separate watchdog restores this exact private process if pytest exits.
    watchdog=subprocess.Popen(['sh','-c','sleep 30; kill -CONT '+str(pids[0])])
    try:
        os.kill(pids[0],signal.SIGSTOP);paused=True
        wait_until('gate becomes unknown with Docker unavailable',lambda:gate_value(url)==0,timeout=20,interval=.5)
        wait_until('test command executed while Docker paused',lambda:done.exists(),timeout=12,interval=.5)
        committed_while_paused=bool(exact_probe_event(observed.files,team.topology,marker,'process_exec'))
        state=next(line for line in Path('/proc',str(pids[0]),'status').read_text().splitlines() if line.startswith('State:'))
        assert state.split()[1]=='T' and time.monotonic()-began<29,'watchdog restored Docker before workload execution proof'
        paused_seconds=time.monotonic()-began
    finally:
        if paused:os.kill(pids[0],signal.SIGCONT)
        watchdog.terminate();watchdog.wait(timeout=5)
    wait_until('exact outage exec committed after recovery',lambda:exact_probe_event(observed.files,team.topology,marker,'process_exec'),timeout=90)
    wait_until('exact outage exit committed after recovery',lambda:exact_probe_event(observed.files,team.topology,marker,'process_exit'),timeout=90)
    wait_until('gate recovers inventory',lambda:gate_value(url)==1,timeout=45)
    wait_until('outage marker queryable',lambda:exact_gateway_event(team.client,team.assignment,team.topology,started,marker),timeout=60)
    (observed.stack.artifact_dir/'prequeue-inventory-fault.json').write_text(json.dumps({'complete':True,'scope':'only verified private dockerd paused; existing owned identity cached','seconds':time.monotonic()-began,'verified_pause_seconds':paused_seconds,'gate_became_unknown':True,'owned_command_executed_while_paused':True,'owned_event_committed_while_paused':committed_while_paused,'exact_exec_and_exit_committed_after_recovery':True,'gate_recovered':True},indent=2))


def test_new_and_deleted_container_events_remain_attributable(observed):
    # Dedicated capture fixture, not a Sysbox-created business node. It uses an
    # existing authorized test topology; no daemon/network outside this fixture.
    team=observed.teams[0];name='cf-churn-'+secrets.token_hex(5);marker=name+'-event';started=time.time_ns()
    image=docker('inspect',team.container,'--format','{{.Config.Image}}').stdout.strip()
    cid=docker('create','--name',name,'--network','none','--label','cyberfield.prequeue.churn='+name,'--label','sysbox.topology='+team.topology,'--entrypoint','sh',image,'-c','/bin/true '+marker+'; sleep 3').stdout.strip()
    try:
        docker('start',cid)
        wait_until('new container first exec committed',lambda:exact_probe_event(observed.files,team.topology,marker,'process_exec'),timeout=60)
        wait_until('new container exit committed',lambda:exact_probe_event(observed.files,team.topology,marker,'process_exit'),timeout=60)
        row=json.loads(docker('inspect',cid).stdout)[0];assert row['Config']['Labels']['cyberfield.prequeue.churn']==name
        docker('rm','-f',cid);cid=None
        wait_until('deleted container event remains queryable',lambda:exact_gateway_event(team.client,team.assignment,team.topology,started,marker),timeout=60)
        (observed.stack.artifact_dir/'prequeue-churn.json').write_text(json.dumps({'complete':True,'new_exec':True,'new_exit':True,'query_after_deletion':True,'scope':'dedicated Docker capture fixture with authorized existing test topology; not a new Sysbox lifecycle acceptance'},indent=2))
    finally:
        if cid:docker('rm','-f',cid,check=False)
