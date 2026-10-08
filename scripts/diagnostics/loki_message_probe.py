#!/usr/bin/env python3
"""Isolated Loki 3.3.2 message-size regression. Uses synthetic records only."""
import argparse
import json
import hashlib
import os
from pathlib import Path
import secrets
import subprocess
import time
import urllib.error
import urllib.parse
import urllib.request


def docker(*args):
    return subprocess.check_output(['docker', *args], text=True, timeout=40).strip()


def probe(image, fixed, gateway_source=None, same_timestamp=False, mixed_timestamps=False):
    topology="cf-campaign-1-team-a-"+hashlib.sha256(b"rev-9").hexdigest()[:8]+"-g0"
    name='cf-loki-message-'+secrets.token_hex(5)
    flags=['-config.file=/etc/loki/local-config.yaml']
    if fixed:
        flags += ['-server.grpc-max-recv-msg-size-bytes=33554432', '-server.grpc-max-send-msg-size-bytes=33554432']
    try:
        docker('run','-d','--name',name,'--label','cyberfield.loki-message-probe='+name,
               '--cpus=2','--memory=1g','--pids-limit=512','--log-opt','max-size=2m','--log-opt','max-file=1',
               '--publish','127.0.0.1::3100',image,*flags)
        port=json.loads(docker('inspect',name))[0]['NetworkSettings']['Ports']['3100/tcp'][0]['HostPort']
        base='http://127.0.0.1:'+port
        deadline=time.monotonic()+60
        while True:
            try:
                with urllib.request.urlopen(base+'/ready',timeout=2) as r: assert r.status==200
                break
            except (urllib.error.URLError,OSError):
                if time.monotonic()>deadline: raise
                time.sleep(.5)
        start=time.time_ns()-1_000_000_000
        def stamp(i):
            if same_timestamp:return start
            if mixed_timestamps:return start+(0 if i==0 else 2000 if i==2999 else 1000)
            return start+(i//2)*1000
        for batch in range(15):
            values=[[str(stamp(i)),json.dumps({'sequence':i,'padding':'x'*2000})] for i in range(batch*200,(batch+1)*200)]
            body=json.dumps({'streams':[{'stream':{'topology':topology,'event_type':'process_exec'},'values':values}]}).encode()
            req=urllib.request.Request(base+'/loki/api/v1/push',body,headers={'Content-Type':'application/json'})
            with urllib.request.urlopen(req,timeout=5) as r: assert r.status==204
            time.sleep(.15)
        q=urllib.parse.urlencode({'query':'{topology='+json.dumps(topology)+',event_type="process_exec"}','start':start,'end':start+3_000_000,'limit':5000,'direction':'forward'})
        begin=time.monotonic(); result={'fixed':fixed,'records_pushed':3000,'same_timestamp':same_timestamp,'mixed_timestamps':mixed_timestamps}
        try:
            with urllib.request.urlopen(base+'/loki/api/v1/query_range?'+q,timeout=5) as r:
                raw=r.read(); payload=json.loads(raw)
            values=[pair for stream in payload['data']['result'] for pair in stream['values']]
            assert {json.loads(v[1])['sequence'] for v in values}==set(range(3000))
            result.update(outcome='complete',records_returned=len(values),response_bytes=len(raw),query_stats=payload['data'].get('stats',{}))
        except TimeoutError:
            result['outcome']='timeout'
        result['elapsed_seconds']=time.monotonic()-begin
        logs=subprocess.run(['docker','logs','--tail','500',name],capture_output=True,text=True,check=True,timeout=10).stderr
        result['message_size_errors']=logs.count('received message larger than max')
        result['oom_killed']=json.loads(docker('inspect',name))[0]['State']['OOMKilled']
        if fixed:
            assert result['outcome']=='complete' and result['response_bytes']>4*1024*1024 and not result['message_size_errors']
        else:
            assert result['outcome']=='timeout' and result['message_size_errors']>0
        if fixed and gateway_source:
            env=dict(os.environ, CF_TEST_LOKI_URL=base, CF_TEST_LOKI_START=str(start), CF_TEST_LOKI_END=str(start+1_500_000), GOMAXPROCS='2')
            run=subprocess.run(['go','test','-p','2','./cmd/cyberfield-gateway','-run','^TestRealLokiGatewayPagination$','-count=1','-v'],cwd=gateway_source,env=env,capture_output=True,text=True,timeout=120)
            result['gateway_test_output']=run.stdout+run.stderr
            assert run.returncode==0, result['gateway_test_output']
        return result
    finally:
        found=docker('ps','-aq','--filter','name=^/'+name+'$')
        if found:
            row=json.loads(docker('inspect',name))[0]
            assert row['Config']['Labels'].get('cyberfield.loki-message-probe')==name
            docker('rm','-f','-v',name)


def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--image',default='grafana/loki:3.3.2');p.add_argument('--output',type=Path,required=True)
    p.add_argument('--gateway-source',type=Path)
    p.add_argument('--same-timestamp',action='store_true',help='seed all 3000 records at the identical nanosecond')
    p.add_argument('--mixed-timestamps',action='store_true',help='one earlier record, 2998 equal timestamp records, one later record')
    args=p.parse_args()
    if args.same_timestamp and args.mixed_timestamps:p.error('choose one timestamp layout')
    with args.output.open('x') as out:
        report={'image':args.image,'image_id':docker('image','inspect',args.image,'--format','{{.Id}}'),'baseline':probe(args.image,False,same_timestamp=args.same_timestamp,mixed_timestamps=args.mixed_timestamps),'fixed':probe(args.image,True,args.gateway_source,args.same_timestamp,args.mixed_timestamps)}
        json.dump(report,out,indent=2);out.write('\n')
    print(json.dumps({k:{f:v for f,v in report[k].items() if f!='query_stats'} for k in ('baseline','fixed')},indent=2))

if __name__=='__main__':main()
