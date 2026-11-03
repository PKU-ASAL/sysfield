"""Real early exclusion of known unrelated container events, with owned controls."""
import json
import time
from pathlib import Path
from tests.e2e.test_observability import observed
from tests.e2e.harness.observability import docker,service_id,emit_probe,find_file_event,gateway_events,has_loki_event,wait_until


def gate_metrics(stack):
    consumer=service_id(stack,'observation-consumer')
    raw=docker('exec',consumer,'wget','-qO-','http://tetragon:2113/metrics').stdout
    selected={}
    for line in raw.splitlines():
        parts=line.split()
        if len(parts)==2 and parts[0].startswith('cyberfield_observation_prequeue_'):selected[parts[0]]=float(parts[1])
    return selected


def test_known_unrelated_flood_excluded_before_archive_queue(observed):
    team=observed.teams[0];stack=observed.stack
    wait_until('verified prequeue inventory',lambda:gate_metrics(stack).get('cyberfield_observation_prequeue_gate_available')==1,timeout=60)
    before=gate_metrics(stack);excluded='cyberfield_observation_prequeue_decisions_total{decision="excluded"}'
    assert excluded in before
    # The web container is owned by this isolated test stack, but has no scenario
    # topology label. Polling settles before generating its unrelated load.
    web=service_id(stack,'web');marker='cf-prequeue-unrelated-'+str(time.time_ns())
    docker('exec',web,'sh','-c','i=0; while [ "$i" -lt 1000 ]; do /bin/true '+marker+'; i=$((i+1)); done')
    wait_until('unrelated events rejected before queue',lambda:gate_metrics(stack).get(excluded,0)>before[excluded],timeout=30)
    owned,started=emit_probe(team.container)
    wait_until('owned marker committed',lambda:find_file_event(observed.files,team.topology,owned,'process_exec'),timeout=60)
    wait_until('owned marker queryable',lambda:has_loki_event(gateway_events(team.client,team.assignment,started),team.topology,owned),timeout=60)
    for directory in observed.files.iterdir():
        if directory.is_dir():assert find_file_event(observed.files,directory.name,marker,'process_exec') is None
    after=gate_metrics(stack)
    (stack.artifact_dir/'prequeue-proof.json').write_text(json.dumps({'complete':True,'unrelated_execs':1000,'excluded_delta':after[excluded]-before[excluded],'gate_available':after['cyberfield_observation_prequeue_gate_available'],'owned_marker_archived_and_queryable':True,'unrelated_marker_not_archived':True,'limits':'excluded counter also includes background unrelated events; not attributed solely to 1000 marker execs'},indent=2))
