"""Provision a private Docker daemon; never give the test daemon the host socket.

The outer daemon is used only to create this labelled runner and import images.
All workload operations execute through its private Unix socket. Failed runs are
retained with their recovery state; removal requires explicit clean proof.
"""
from __future__ import annotations
import argparse
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import time


def runner_args(name, source, artifacts, image):
    if not re.fullmatch(r'cf-soak-[0-9a-f]{10}',name):raise ValueError('invalid runner identity')
    return ['docker','run','-d','--name',name,'--label','cyberfield.soak.runner='+name,
            '--privileged','--cpus=4','--memory=12g','--memory-swap=12g','--pids-limit=16384',
            '--log-driver=json-file','--log-opt','max-size=10m','--log-opt','max-file=3',
            '--env','DOCKER_TLS_CERTDIR=',
            '--mount',f'type=bind,src={source},dst={source},readonly',
            '--mount',f'type=bind,src={artifacts},dst={artifacts}',image,'dockerd','--host=unix:///var/run/docker.sock',
            '--storage-driver=overlay2','--log-driver=json-file','--log-opt=max-size=5m','--log-opt=max-file=2']


def validate_isolation(outer_id,inner_id,outer_net,inner_net):
    if not outer_id or not inner_id or outer_id==inner_id:raise ValueError('Docker daemon is not isolated')
    if not outer_net or outer_net==inner_net:raise ValueError('network namespace is not isolated')


def may_remove(result):
    return result.get('success') is True and result.get('cleanup_verified') is True


def output(args):
    return subprocess.check_output(args,text=True,timeout=30).strip()


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source',type=Path,required=True)
    parser.add_argument('--artifacts',type=Path,required=True)
    parser.add_argument('--sensor-image', help='Verified in-process observation source image')
    parser.add_argument('--runner-image',default='cyberfield-soak-runner:local')
    parser.add_argument('--sysbox-image',required=True)
    parser.add_argument('--platform-image',required=True)
    parser.add_argument('--web-image',required=True)
    parser.add_argument('--mock-image',required=True)
    parser.add_argument('--load-image',action='append',default=[])
    parser.add_argument('--duration',type=int,default=1800)
    parser.add_argument('--teams',type=int,default=10)
    parser.add_argument('--workers',type=int,default=4)
    parser.add_argument('--suite',choices=['soak','observability','resource-execution','agent-crash','capture-pressure'],default='soak')
    parser.add_argument('--capture-discovery',action='store_true',help='measure overloaded capture stages; initial and recovery controls still required')
    args=parser.parse_args()
    if args.capture_discovery and args.suite!='capture-pressure':parser.error('capture-discovery requires capture-pressure suite')
    if not 60<=args.duration<=3600 or not 2<=args.teams<=20 or not 1<=args.workers<=4:parser.error('outside validated resource budget')
    if args.suite in ('observability','capture-pressure') and not args.sensor_image:parser.error('observability requires --sensor-image')
    images=list(dict.fromkeys([args.sysbox_image,args.platform_image,args.web_image,args.mock_image,*([args.sensor_image] if args.sensor_image else []),*args.load_image]))
    image_ids={image:output(['docker','image','inspect',image,'--format','{{.Id}}']) for image in images}
    source=args.source.resolve();artifacts=args.artifacts.resolve()
    if artifacts.is_relative_to('/tmp'):parser.error('DinD mounts a private /tmp; choose an artifact path outside /tmp')
    if artifacts.exists():parser.error('artifact directory must be new')
    artifacts.mkdir(parents=True,mode=0o700)
    name='cf-soak-'+secrets.token_hex(5)
    outer_id=output(['docker','info','--format','{{.ID}}'])
    outer_net=os.readlink('/proc/self/ns/net')
    subprocess.run(runner_args(name,source,artifacts,args.runner_image),check=True,stdout=subprocess.DEVNULL)
    proof={'runner':name,'outer_daemon':outer_id,'outer_netns':outer_net,'images':image_ids,'limits':{'cpus':4,'memory_gib':12,'pids':16384}}
    (artifacts/'runner.json').write_text(json.dumps(proof,indent=2))
    try:
        for _ in range(60):
            check=subprocess.run(['docker','exec',name,'docker','info','--format','{{.ID}}'],capture_output=True,text=True,timeout=10)
            if check.returncode==0 and check.stdout.strip():break
            time.sleep(1)
        else:raise RuntimeError('isolated daemon did not start')
        inner_id=check.stdout.strip();inner_net=output(['docker','exec',name,'readlink','/proc/self/ns/net'])
        validate_isolation(outer_id,inner_id,outer_net,inner_net)
        proof.update(inner_daemon=inner_id,inner_netns=inner_net)
        (artifacts/'runner.json').write_text(json.dumps(proof,indent=2))
        for image in images:
            producer=subprocess.Popen(['docker','save',image],stdout=subprocess.PIPE)
            try:
                subprocess.run(['docker','exec','-i',name,'docker','load'],stdin=producer.stdout,check=True,stdout=subprocess.DEVNULL)
            finally:
                producer.stdout.close()
                if producer.poll() is None:producer.wait(timeout=60)
            if producer.returncode!=0:raise RuntimeError('image export failed')
            imported=output(['docker','exec',name,'docker','image','inspect',image,'--format','{{.Id}}'])
            if imported!=image_ids[image]:raise RuntimeError('imported image identity changed')
        env=['-e',f'SYSBOX_IMAGE={args.sysbox_image}','-e','E2E_SOAK=1','-e',f'E2E_SOAK_PLATFORM_IMAGE={args.platform_image}','-e',f'E2E_SOAK_WEB_IMAGE={args.web_image}','-e',f'E2E_SOAK_MOCK_IMAGE={args.mock_image}','-e',f'E2E_SOAK_SECONDS={args.duration}',
             '-e',f'E2E_SOAK_TEAMS={args.teams}','-e',f'E2E_RECONCILE_WORKERS={args.workers}',
             '-e',f'E2E_SOAK_DAEMON={inner_id}','-e',f'E2E_SOAK_PROOF={artifacts}/runner.json']
        if args.sensor_image:env+=['-e','E2E_OBSERVATION_SOURCE_IMAGE='+args.sensor_image]
        if args.capture_discovery:env+=['-e','E2E_CAPTURE_DISCOVERY=1']
        module={'soak':'test_soak.py','observability':'test_observability.py','resource-execution':'test_resource_execution.py','agent-crash':'test_agent_crash.py','capture-pressure':'test_capture_pressure.py'}[args.suite]
        if args.suite!='soak':
            env+=['-e',f'PYTHONPATH={source}/scripts/soak']
        plugins=[] if args.suite=='soak' else ['-p','prebuilt_plugin']
        cmd=['docker','exec',*env,'-w',str(source),name,'python3','-m','pytest',*plugins,'tests/e2e/'+module,'-vv','--tb=short',
             '-p','no:cacheprovider','--basetemp',str(artifacts/'data'),'--junitxml',str(artifacts/'results.xml')]
        with (artifacts/'run.log').open('w') as stream:result=subprocess.run(cmd,stdout=stream,stderr=subprocess.STDOUT)
        report_code='import pathlib,json,sys; print(json.dumps([json.loads(p.read_text()) for p in pathlib.Path(sys.argv[1]).rglob("soak-result.json")]))'
        reports=json.loads(output(['docker','exec',name,'python3','-c',report_code,str(artifacts/'data')]))
        clean=result.returncode==0 and ((len(reports)==1 and may_remove(reports[0])) if args.suite=='soak' else not output(['docker','exec',name,'docker','ps','-aq']))
        if not clean:raise RuntimeError('acceptance incomplete; runner retained with journal')
        subprocess.run(['docker','rm','-f','-v',name],check=True,stdout=subprocess.DEVNULL)
        print('passed; removed isolated runner',name)
    except BaseException:
        print('retained isolated runner and recovery state:',name,'artifacts:',artifacts,flush=True)
        raise


if __name__=='__main__':main()
