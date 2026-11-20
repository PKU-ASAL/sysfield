#!/usr/bin/env python3
"""Build/publish an additive runtime upgrade over immutable previous GHCR images.

Preserves application layers and VPN materials. Does not modify scenario refs;
review output release.json, then promote it with matching HCL/images.json.
"""
import argparse,datetime,hashlib,json,pathlib,re,subprocess,time,urllib.parse,urllib.request

def run(*args):return subprocess.check_output(args,text=True)
def manifest(repo,digest):
 scope=repo.removeprefix('ghcr.io/')
 with urllib.request.urlopen('https://ghcr.io/token?'+urllib.parse.urlencode({'service':'ghcr.io','scope':'repository:'+scope+':pull'}),timeout=30) as r:token=json.load(r)['token']
 req=urllib.request.Request('https://ghcr.io/v2/'+scope+'/manifests/'+digest,headers={'Authorization':'Bearer '+token,'Accept':'application/vnd.oci.image.manifest.v1+json,application/vnd.docker.distribution.manifest.v2+json'})
 with urllib.request.urlopen(req,timeout=60) as r:raw=r.read()
 assert 'sha256:'+hashlib.sha256(raw).hexdigest()==digest
 obj=json.loads(raw);assert 'config' in obj;return obj

def main():
 p=argparse.ArgumentParser(description=__doc__);p.add_argument('--previous-release',required=True,type=pathlib.Path);p.add_argument('--release',required=True);p.add_argument('--output-dir',required=True,type=pathlib.Path);p.add_argument('--docker-config',required=True,type=pathlib.Path);p.add_argument('--publish',action='store_true');a=p.parse_args()
 assert re.fullmatch('[a-z0-9][a-z0-9-]+',a.release)
 s=pathlib.Path(__file__).resolve().parents[2];old=json.loads(a.previous_release.read_text());out=a.output_dir.resolve();out.mkdir(parents=True,exist_ok=True);repo=old['repository'];assert repo=='ghcr.io/fwhong/cyberfield-l3-manufacturing'
 # Input recipe must have been built and tested before publishing.
 tool=json.loads(run('docker','image','inspect','ws-runtime-tools:v1'))[0]
 assert tool['Architecture']=='amd64';results=[]
 for row in old['images']:
  resource=row['resource'];assert re.fullmatch('[a-z0-9]+',resource)
  base=row['reference'];assert re.fullmatch(re.escape(repo)+r'@sha256:[0-9a-f]{64}',base)
  # Retain each original image under a backup tag; never prune or rewrite old release tags.
  info=json.loads(run('docker','image','inspect',base))[0]
  run('docker','tag',info['Id'],'cyberfield-backup/l3:'+resource+'-'+a.release)
  recipe='ARG BASE_IMAGE\nFROM ws-runtime-tools:v1 AS runtime\nFROM ${BASE_IMAGE}\nCOPY --from=runtime /runtime /opt/ws-runtime/runtime\n'
  if resource=='clamav':recipe+='HEALTHCHECK --interval=20s --timeout=5s --start-period=180s --retries=5 CMD ["/opt/ws-runtime/runtime", "http-check", "3311", "/PING"]\n'
  if resource=='gogs':recipe+='HEALTHCHECK --interval=30s --timeout=5s --retries=3 CMD ["/opt/ws-runtime/runtime", "http-check", "3000", "/healthcheck"]\n'
  dockerfile=out/(resource+'.Dockerfile');dockerfile.write_text(recipe)
  local='cf-l3-runtime-upgrade:'+resource+'-'+a.release
  with (out/('build-'+resource+'.log')).open('w') as log:
   subprocess.run(['docker','build','--platform','linux/amd64','-t',local,'--build-arg','BASE_IMAGE='+base,'-f',str(dockerfile),str(s/'build/runtime')],check=True,stdout=log,stderr=subprocess.STDOUT)
  image=json.loads(run('docker','image','inspect',local))[0]
  assert image['RootFS']['Layers'][:-1]==info['RootFS']['Layers'],'application base changed'
  for key in ['Env','Entrypoint','Cmd','User','WorkingDir','ExposedPorts','Volumes','StopSignal']:
   assert image['Config'].get(key)==info['Config'].get(key),(resource,key)
  if resource not in ['clamav','gogs']:assert image['Config'].get('Healthcheck')==info['Config'].get('Healthcheck')
  tag=repo+':'+resource+'-'+a.release
  result={**row,'base_reference':base,'build_tag':local,'local_image_id':image['Id'],'tag':tag,'runtime_tool_image_id':tool['Id']}
  if a.publish:
   run('docker','tag',image['Id'],tag)
   pushlog=out/('push-'+resource+'.log')
   for attempt in range(3):
    with pushlog.open('w') as log:ret=subprocess.run(['docker','--config',str(a.docker_config),'push','--platform','linux/amd64',tag],stdout=log,stderr=subprocess.STDOUT,timeout=1800)
    if ret.returncode==0:break
    time.sleep(3)
   else:raise RuntimeError('push failed: '+resource)
   digest=re.findall(r'digest:\s*(sha256:[0-9a-f]{64})',pushlog.read_text())[-1]
   m=manifest(repo,digest)
   result.update(reference=repo+'@'+digest,manifest_digest=digest,config_digest=m['config']['digest'],anonymous_manifest_verified=True)
   keys=['Env','Entrypoint','Cmd','User','WorkingDir','ExposedPorts','Volumes','Healthcheck','StopSignal']
   fingerprint={'os':image['Os'],'arch':image['Architecture'],'rootfs':image['RootFS']['Layers'],'config':{k:image['Config'].get(k) for k in keys}}
   result['rootfs_config_sha256']=hashlib.sha256(json.dumps(fingerprint,sort_keys=True,separators=(',',':')).encode()).hexdigest()
  else:
   result.pop('reference',None);result['anonymous_manifest_verified']=False
  (out/('image-'+resource+'.json')).write_text(json.dumps(result,indent=2)+'\n');results.append(result);print('COMPLETE '+resource,flush=True)
 if a.publish:
  release={**old,'release':a.release,'created_at':datetime.datetime.now(datetime.timezone.utc).isoformat(),'source_commit':run('git','-C',str(s),'rev-parse','HEAD').strip(),'images':results,'build_method':'additive static runtime layer over each previous pinned image; original application layers unchanged','previous_release':old['release'],'source_build_manifest_sha256':hashlib.sha256((s/'build/images.source.json').read_bytes()).hexdigest(),'runtime_source_sha256':hashlib.sha256((s/'build/runtime/runtime.c').read_bytes()).hexdigest()}
  for path,digest in release['artifacts_sha256'].items():assert hashlib.sha256((s/path).read_bytes()).hexdigest()==digest
  (out/'release.json').write_text(json.dumps(release,indent=2)+'\n')
if __name__=='__main__':main()
