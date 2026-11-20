#!/usr/bin/env python3
"""Admin post-start verification. No flag values or credentials are emitted."""
import argparse,concurrent.futures,datetime,ipaddress,json,pathlib,re,subprocess,sys
p=argparse.ArgumentParser();p.add_argument('topology');a=p.parse_args()
if not re.fullmatch(r'cf-[a-z0-9-]+',a.topology):p.error('invalid topology')
root=pathlib.Path(__file__).resolve().parents[2];h=(root/'sysbox/field.sysbox.hcl').read_text();prefix='sysbox-lab-'+a.topology
# 期望规模直接从拓扑推导，避免拓扑增删后验收脚本里的硬编码数字过期。
want_nodes=len(re.findall(r'(?m)^resource "sysbox_node"',h));want_routers=len(re.findall(r'(?m)^resource "sysbox_router"',h))
want_containers=want_nodes+want_routers
ids=subprocess.check_output(['docker','ps','-aq','--filter','name='+prefix],text=True).split()
cs=json.loads(subprocess.check_output(['docker','inspect',*ids],text=True)) if ids else []
nodes={c['Name'].removeprefix('/'+prefix+'-node-'):c for c in cs if c['Name'].startswith('/'+prefix+'-node-')}
ips={}
for name,c in nodes.items():
 env=dict(e.split('=',1) for e in c['Config']['Env'] if '=' in e)
 if 'SELF_IP' in env:
  block=re.search(r'resource "sysbox_node" "'+re.escape(name)+r'" \{(.*?)(?=\nresource |\ncheck |\Z)',h,re.S)[1]
  key=re.search(r'SELF_IP = "\$\{local\.([^}]+)\}"',block)
  if key:ips[key[1]]=env['SELF_IP']
def run(n,argv,timeout=25):
 r=subprocess.run(['docker','exec',prefix+'-node-'+n,*argv],capture_output=True,text=True,timeout=timeout)
 return r.returncode,(r.stdout+r.stderr)
def check(m):
 name,b=m[1],m[2];node=re.search(r'node\s*=\s*sysbox_node\.([\w-]+)\.id',b);arg=re.search(r'argv\s*=\s*(\[.*\])',b)
 if not node or not arg:return {'name':name,'pass':False,'error':'unparsed check'}
 argv=json.loads(arg[1]);cmd=argv[-1].replace('%%{','%{').replace('$${','${')
 cmd=re.sub(r'\$\{local\.([a-z_0-9]+)\}',lambda x:ips[x[1]],cmd)
 # A distinct executable prevents ETXTBSY while the original service/bridge is alive.
 cmd=re.sub(r'/tmp/probe-[\w-]+(?![\w.-])', '/tmp/verify-'+name, cmd)
 cmd=cmd.replace('-wait 600s','-wait 3s').replace('seq 1 150','seq 1 1').replace('seq 1 60','seq 1 1')
 argv[-1]=cmd
 try: rc,output=run(node[1],argv)
 except subprocess.TimeoutExpired:return {'name':name,'node':node[1],'pass':False,'error':'timeout'}
 return {'name':name,'node':node[1],'pass':rc==0,'exit':rc,'detail':output[-400:].strip() if rc else ''}
checks=list(re.finditer(r'check "([^"]+)" \{(.*?)(?=\ncheck |\noutput |\Z)',h,re.S))
with concurrent.futures.ThreadPoolExecutor(max_workers=4) as pool:results=list(pool.map(check,checks))
routers=[]
for name in ['gw_edge','gw_core']:
 r=subprocess.run(['docker','exec',prefix+'-router-'+name,'sh','-ec',"/opt/ws-net/nft list table ip6 ws_ipv6 | grep -q 'admin-prohibited'"],capture_output=True,text=True,timeout=10)
 routers.append({'name':name,'ipv6_isolated':r.returncode==0})
summary={'at':datetime.datetime.now(datetime.timezone.utc).isoformat(),'topology':a.topology,'nodes':[{ 'name':c['Name'].removeprefix('/'+prefix+'-'),'status':c['State']['Status'],'oom':c['State']['OOMKilled'],'restarts':c['RestartCount'],'health':c['State'].get('Health',{}).get('Status','not-configured')} for c in cs], 'checks':results,'routers':routers}
summary['expected']={'containers':want_containers,'nodes':want_nodes,'routers':want_routers,'observed_containers':len(cs),'observed_nodes':len(nodes)}
summary['pass']=all(r['ipv6_isolated'] for r in routers) and len(cs)==want_containers and len(nodes)==want_nodes and all(c['State']['Running'] and not c['State']['OOMKilled'] and c['State'].get('Health',{}).get('Status','healthy')=='healthy' for c in cs) and all(r['pass'] for r in results)
print(json.dumps(summary,indent=2));sys.exit(0 if summary['pass'] else 1)
