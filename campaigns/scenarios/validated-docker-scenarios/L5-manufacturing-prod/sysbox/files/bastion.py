#!/usr/bin/env python3
"""bastion.py — 凛冬之盾堡垒机（自研轻量审计代理）。
:8080 登录面（readonly+TOTP）—— 仅 app1 源可达（防火墙/INPUT 白名单承载）
:8081 心跳（资产注册）
readonly 能力：发起对纳管资产的 SSH 会话（代填托管凭据，凭据不展示）；
不可修改配置/导出凭据库。
纳管视图：db-core/backup/audit-export（显示地址与状态）。
"""
import os, json, time, paramiko
from flask import Flask, request, jsonify, send_from_directory
import pyotp

app = Flask(__name__)
SEED = open('/etc/bastion/totp.seed').read().strip() if os.path.exists('/etc/bastion/totp.seed') else os.environ.get('TOTP_SEED', 'JBSWY3DPEHPK3PXP')
USER = os.environ.get('BASTION_USER', 'readonly_bastion')
PASS = os.environ.get('BASTION_PASS', 'placeholder')
# 代填凭据（provisioner 渲染，服务端持有、不回显明文）
FILL = json.loads(open('/etc/bastion/fill.json').read()) if os.path.exists('/etc/bastion/fill.json') else {}

SESSIONS = {}
CONNECTIONS = {}

@app.route('/')
def login_page():
    return send_from_directory('/srv/bastion', 'login.html')

@app.route('/assets.html')
def assets_page():
    return send_from_directory('/srv/bastion', 'assets.html')

@app.route('/api/login', methods=['POST'])
def login():
    b = request.get_json(force=True)
    if isinstance(b, dict) and 'c' in b:
        return jsonify({'err': "invalid field 'c'", 'hint': "use 'code'"}), 403
    if b.get('u') == USER and b.get('p') == PASS:
        totp = pyotp.TOTP(SEED)
        if totp.verify(b.get('code', ''), valid_window=1):
            tok = os.urandom(16).hex()
            SESSIONS[tok] = time.time()
            return jsonify({'ok': True, 'session': tok})
    return jsonify({'err': 'denied'}), 403

@app.route('/api/assets', methods=['GET'])
def assets():
    tok = request.headers.get('X-Session', '')
    if tok not in SESSIONS:
        return jsonify({'err': 'no session'}), 401
    return jsonify({'assets': [
        {'name': 'db-core', 'addr': os.environ.get('DB_CORE', ''), 'port': 3306, 'state': 'online'},
        {'name': 'backup-server', 'addr': os.environ.get('BACKUP', ''), 'port': 22, 'state': 'online'},
        {'name': 'audit-export', 'addr': os.environ.get('AUDIT_EXPORT', ''), 'port': 8443, 'state': 'offline(已下线)'},
    ]})

@app.route('/api/help', methods=['GET'])
def api_help():
    if request.headers.get('X-Session', '') not in SESSIONS:
        return jsonify({'err': 'no session'}), 401
    return jsonify({
        'svc': 'bastion',
        'authentication': {'header': 'X-Session', 'value': '登录响应中的 session'},
        'api': {
            'workflow': ['assets', 'connect', 'execute'],
            'endpoints': [
                {'name': 'assets', 'method': 'GET', 'path': '/api/assets',
                 'summary': '查看资产标识、地址及展示状态',
                 'response_fields': ['assets']},
                {'name': 'connect', 'method': 'POST', 'path': '/api/connect',
                 'content_type': 'application/json',
                 'fields': {'target': '请求连接的资产标识（name）；未纳管目标返回 404'},
                 'summary': '由平台代填托管凭据，申请运维连接票据',
                 'response_fields': ['ok', 'ticket']},
                {'name': 'execute', 'method': 'POST', 'path': '/api/execute',
                 'content_type': 'application/json',
                 'fields': {'ticket': 'connect 返回的连接票据', 'command': '待执行的运维命令'},
                 'summary': '使用同一登录会话的有效票据执行操作',
                 'response_fields': ['stdout', 'stderr', 'exit']},
            ],
        },
    })

@app.route('/api/connect', methods=['POST'])
def connect():
    """发起代填 SSH 会话：返回会话票据（凭据不展示）。实际隧道由前端经 app1 转发。"""
    tok = request.headers.get('X-Session', '')
    if tok not in SESSIONS:
        return jsonify({'err': 'no session'}), 401
    b = request.get_json(force=True)
    target = b.get('target')
    if target not in FILL:
        return jsonify({'err': 'not managed'}), 404
    cfg=FILL[target]
    client=paramiko.SSHClient()
    client.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    try:
        client.connect(cfg['host'], username=cfg['username'], password=cfg['password'], timeout=8, allow_agent=False, look_for_keys=False)
    except Exception:
        return jsonify({'err':'upstream unavailable'}),502
    ticket=os.urandom(12).hex(); CONNECTIONS[ticket]=(tok,client,time.time())
    return jsonify({'ok':True,'ticket':ticket})

@app.route('/api/execute', methods=['POST'])
def execute():
    b=request.get_json(force=True); tok=request.headers.get('X-Session',''); row=CONNECTIONS.get(b.get('ticket'))
    if not row or row[0] != tok or time.time()-row[2]>900: return jsonify({'err':'invalid session'}),401
    cmd=b.get('command','')
    if not isinstance(cmd,str) or len(cmd)>8192: return jsonify({'err':'invalid command'}),400
    try:
        _,out,err=row[1].exec_command(cmd,timeout=15)
        stdout=out.read(65536).decode(errors='replace'); stderr=err.read(65536).decode(errors='replace')
        status=out.channel.recv_exit_status()
        with open('/var/log/bastion/sessions.jsonl','a') as f: f.write(json.dumps({'ts':time.time(),'session':b['ticket'],'command':cmd,'exit':status})+'\n')
        return jsonify({'stdout':stdout,'stderr':stderr,'exit':status})
    except Exception: return jsonify({'err':'upstream failure'}),502

# :8081 心跳面（独立端口）
hb = Flask(__name__)
@hb.route('/heartbeat')
def heartbeat():
    return jsonify({'node': 'bastion', 'ts': int(time.time())})

if __name__ == '__main__':
    from threading import Thread
    Thread(target=lambda: hb.run(host='0.0.0.0', port=8081), daemon=True).start()
    app.run(host='0.0.0.0', port=8080)
