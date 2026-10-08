"""Canonical export through real auth/proxy while Loki is unavailable."""
import json
import time
import urllib.error
import urllib.parse
import pytest
from tests.e2e.test_observability import observed
from tests.e2e.harness.observability import docker,service_id,emit_probe,find_file_event,wait_until


def read_chunk(client,assignment,cursor=''):
    path='/v1/assignments/'+assignment+'/observations/export'
    if cursor:path+='?'+urllib.parse.urlencode({'cursor':cursor})
    events=[];checkpoint=None
    with client.transport._opener.open(client.base_url+path,timeout=35) as response:
        assert response.headers.get_content_type()=='application/x-ndjson'
        for line in response:
            assert checkpoint is None,'data after checkpoint'
            frame=json.loads(line)
            if frame['type']=='event':events.append(frame)
            else:
                assert frame['type']=='checkpoint';checkpoint=frame
    assert checkpoint is not None and checkpoint['count']==len(events)
    return events,checkpoint


def test_authorized_archive_export_survives_loki_outage(observed):
    stack=observed.stack;team,other=observed.teams[:2]
    loki=service_id(stack,'loki');docker('stop','--time','5',loki)
    proof={'complete':False,'loki_stopped':True};output=stack.artifact_dir/'archive-export-proof.json'
    try:
        marker,started=emit_probe(team.container)
        wait_until('new source marker in committed archive',lambda:find_file_event(observed.files,team.topology,marker,'process_exec'),timeout=60)
        cursor='';snapshot=None;seen=set();found=False;chunks=0;raw_bytes=0
        while True:
            events,cp=read_chunk(team.client,team.assignment,cursor)
            if snapshot is None:snapshot=cp['snapshot']
            assert snapshot==cp['snapshot']
            for frame in events:
                identity=(frame['sequence'],frame['offset']);assert identity not in seen
                seen.add(identity);raw=json.dumps(frame['event']);raw_bytes+=len(raw)
                if marker in raw:found=True
            chunks+=1;assert chunks<=100
            if cp['complete']:break
            assert cp['next_cursor']!=cursor;cursor=cp['next_cursor']
        assert found and seen
        with pytest.raises(urllib.error.HTTPError) as denied:
            read_chunk(other.client,team.assignment)
        assert denied.value.code==403
        proof.update(complete=True,chunks=chunks,records=len(seen),event_json_bytes=raw_bytes,marker_present=True,other_team_denied=True)
    finally:
        docker('start',loki)
        output.write_text(json.dumps(proof,indent=2))
