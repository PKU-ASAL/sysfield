#!/usr/bin/env python3
"""Local readiness: native package/protocol, low-privilege worker and real event file."""
import importlib.metadata as md,json,os,pathlib,socket,urllib.request
node=os.environ['NODE_NAME']
workers=[]
for p in pathlib.Path('/proc').iterdir():
    if not p.name.isdigit(): continue
    try:
        if 'twistd' in p.joinpath('cmdline').read_bytes().decode(errors='ignore'):
            workers.append('\nUid:\t1001\t' in p.joinpath('status').read_text())
    except (FileNotFoundError, ProcessLookupError, PermissionError):
        continue
assert any(workers), 'low privilege Twisted worker missing'

if node == 'honeypot-office':
    assert md.version('cowrie') == '3.1.1'
    with socket.create_connection(('127.0.0.1',22),timeout=3) as s:
        assert s.recv(200).startswith(b'SSH-2.0-')
else:
    assert md.version('opencanary') == '0.9.10'
    conf=json.loads(pathlib.Path('/etc/opencanaryd/opencanary.conf').read_text())
    assert conf['device.node_id']==node and conf['portscan.enabled'] is False
    with urllib.request.urlopen('http://127.0.0.1:8080/', timeout=3) as response:
        assert response.status==200 and b'<html' in response.read().lower()
assert pathlib.Path('/var/lib/honeypot/hits.jsonl').is_file()
print('native honeypot ready')
