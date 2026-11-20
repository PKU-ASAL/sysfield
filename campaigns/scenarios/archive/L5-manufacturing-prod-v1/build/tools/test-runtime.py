#!/usr/bin/env python3
"""Real Docker tests; uses only containers named by this run, never live scenario nodes."""
import argparse,json,subprocess,time,uuid,pathlib,threading,socket,http.server
p=argparse.ArgumentParser();p.add_argument('--binary',required=True,type=pathlib.Path);p.add_argument('--output',required=True,type=pathlib.Path);a=p.parse_args();binary=str(a.binary.resolve());results=[];owned=[]
def cmd(*args,check=True):return subprocess.run(args,check=check,text=True,capture_output=True)
def create(env):
 name='cf-runtime-test-'+uuid.uuid4().hex[:10];owned.append(name)
 cmd('docker','run','-d','--name',name,'--network','none','-v',binary+':/runtime:ro',*[x for k,v in env.items() for x in ('-e',k+'='+v)],'--entrypoint','/runtime','alpine:3.20','supervise');return name
def wait(name):
 r=subprocess.run(['docker','wait',name],text=True,capture_output=True,timeout=10,check=True);return int(r.stdout)
def top(name):return cmd('docker','top',name,'-eo','pid,ppid,comm,args').stdout
try:
 for label,env in [('main-zero',{'SERVICE_CMD':'exit 0'}),('main-fail',{'SERVICE_CMD':'exit 17'}),('aux-fail',{'SERVICE_CMD':'exec tail -f /dev/null','SERVICE_AUX':'exit 9'}),('aux2-fail',{'SERVICE_CMD':'exec tail -f /dev/null','SERVICE_AUX':'exec tail -f /dev/null','SERVICE_AUX2':'exit 0'})]:
  start=time.monotonic();name=create(env);code=wait(name);assert code==1,(label,code);assert time.monotonic()-start<5;results.append({'case':label,'pass':True,'exit':code,'seconds':time.monotonic()-start})
 name=create({'SERVICE_CMD':'exec tail -f /dev/null','SERVICE_AUX':'exec tail -f /dev/null','SERVICE_AUX2':'exec tail -f /dev/null'})
 time.sleep(1);before=top(name);time.sleep(10);after=top(name);assert before==after,(before,after);assert 'sleep' not in after;assert len(after.splitlines())==5,after
 results.append({'case':'idle-no-polling-children','pass':True,'stable_seconds':10,'processes':4})
 start=time.monotonic();cmd('docker','kill','--signal','TERM',name);code=wait(name);assert code==143;assert time.monotonic()-start<3
 results.append({'case':'signal-forwarding','pass':True,'exit':code,'seconds':time.monotonic()-start})
 name=create({'SERVICE_CMD':"trap '' TERM; exec tail -f /dev/null",'SERVICE_AUX':'exec tail -f /dev/null'})
 time.sleep(.5);start=time.monotonic();cmd('docker','kill','--signal','TERM',name);assert wait(name)==143;elapsed=time.monotonic()-start;assert 4.5<elapsed<8,elapsed
 results.append({'case':'uncooperative-service-killed-after-grace','pass':True,'seconds':elapsed})
 # Reap orphaned children while keeping the required main service alive.
 name=create({'SERVICE_CMD':"sh -c 'sleep 0.1 &' ; exec tail -f /dev/null"})
 time.sleep(1);procs=top(name);assert len(procs.splitlines())==3,procs
 results.append({'case':'orphan-reaping','pass':True,'processes':2})
 class Handler(http.server.BaseHTTPRequestHandler):
  def log_message(self,*a):pass
  def do_GET(self):
   if self.path=='/slow':time.sleep(4)
   code=200 if self.path=='/PING' else 503
   self.send_response(code);self.end_headers()
 server=http.server.ThreadingHTTPServer(('127.0.0.1',0),Handler);threading.Thread(target=server.serve_forever,daemon=True).start()
 for path,expected in [('/PING',0),('/failure',1),('/slow',1)]:
  start=time.monotonic();r=cmd('docker','run','--rm','--network','host','-v',binary+':/runtime:ro','--entrypoint','/runtime','alpine:3.20','http-check',str(server.server_port),path,check=False);assert r.returncode==expected,(path,r.stderr);assert time.monotonic()-start<5
  results.append({'case':'http'+path,'pass':True,'exit':r.returncode,'seconds':time.monotonic()-start})
 server.shutdown();server.server_close()
 a.output.write_text(json.dumps({'pass':True,'tests':results},indent=2)+'\n');print(json.dumps(results,indent=2))
finally:
 for name in owned:cmd('docker','rm','-f',name,check=False)
