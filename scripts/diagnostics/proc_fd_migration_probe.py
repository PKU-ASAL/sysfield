#!/usr/bin/env python3
"""Fresh proc FD reads across migration in an owned private-cgroup container.

Uses the local cyberfield-soak-runner image; no source or production mounts.
Requires a Docker host with cgroup v2 and explicit private cgroup namespaces.
"""
import json,secrets,subprocess
name='cf-proc-fd-'+secrets.token_hex(5)
code='''import os,subprocess,secrets
from pathlib import Path
cg=Path('/sys/fs/cgroup');assert (cg/'cgroup.controllers').exists()
assert Path('/proc/self/cgroup').read_text().strip()=='0::/','requires private cgroup root'
target=cg/('cf-proc-read-'+secrets.token_hex(4));target.mkdir()
p=subprocess.Popen(['sleep','20']);fd=None
try:
 fd=os.open('/proc/'+str(p.pid)+'/cgroup',os.O_RDONLY);before=os.pread(fd,65537,0)
 (target/'cgroup.procs').write_text(str(p.pid));after=os.pread(fd,65537,0)
 assert before!=after and target.name.encode() in after
 (cg/'cgroup.procs').write_text(str(p.pid));again=os.pread(fd,65537,0)
 assert again==before
 print('fresh cgroup read via same fd across private test child migration: passed')
finally:
 if fd is not None:os.close(fd)
 p.terminate();p.wait(timeout=5);target.rmdir()
'''
try:
 subprocess.run(['docker','run','--name',name,'--label','cyberfield.proc-fd-probe='+name,'--privileged','--cgroupns=private','--network','none','--cpus=.5','--memory=128m','--pids-limit=32','--entrypoint','python3','cyberfield-soak-runner:local','-c',code],check=True,timeout=45)
finally:
 p=subprocess.run(['docker','inspect',name],capture_output=True,text=True,timeout=10)
 if p.returncode==0:
  r=json.loads(p.stdout)[0];assert r['Config']['Labels']['cyberfield.proc-fd-probe']==name
  subprocess.run(['docker','rm','-f',name],check=True,stdout=subprocess.DEVNULL,timeout=15)
