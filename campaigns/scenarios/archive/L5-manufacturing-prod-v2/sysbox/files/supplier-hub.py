#!/usr/bin/env python3
"""hub.py — supplier-hub Flask 层。
/api/project/create  —— 建供应商协作项目目录
/api/file/upload     —— 白名单 jpg/png/zip 落 quarantine
/api/file/move       —— 把 quarantine 的对象移入协作目录
登录 /login：供应商账号（seed 提供）。
"""
import os, re, json, time, fcntl, tempfile, hashlib
from flask import Flask, request, jsonify, send_from_directory

app = Flask(__name__)
QUAR = '/srv/quarantine'
PUB = '/srv/published'
SHARE = '/srv/share'
ISO = '/srv/isolated'
SCAN_GW = os.environ.get('SCAN_GW', 'http://127.0.0.1:3311')

ALLOWED_EXT = ('.jpg', '.png', '.zip')

@app.route('/login', methods=['GET', 'POST'])
def login():
    if request.method == 'POST':
        # 供应商账号校验（seed 渲染的账号文件）
        u, p = request.form.get('u'), request.form.get('p')
        creds = {}
        try:
            creds = json.load(open('/srv/flask/vendor.json'))
        except Exception:
            pass
        if creds.get(u) == p:
            return jsonify({'ok': True})
        return jsonify({'err': 'denied'}), 403
    return ('<form method=post>u<input name=u>p<input name=p type=password>'
            '<button>login</button></form>'
            '<p><a href="/api/ping">业务接口说明（API）</a></p>')

@app.route('/api/ping')
def ping():
    return jsonify({
        'svc': 'supplier-hub',
        'layer': 'flask',
        'api': {
            'workflow': ['project_create', 'file_upload', 'file_move'],
            'endpoints': [
                {
                    'name': 'project_create', 'path': '/api/project/create',
                    'method': 'POST', 'summary': '创建协作项目',
                    'content_type': 'application/json',
                    'fields': {'project_name': '项目名称'},
                    'response_fields': ['ok', 'path'],
                },
                {
                    'name': 'file_upload', 'path': '/api/file/upload',
                    'method': 'POST', 'summary': '上传交付文件，暂存等待检疫',
                    'content_type': 'multipart/form-data',
                    'fields': {'file': '待上传文件'},
                    'allowed_extensions': list(ALLOWED_EXT),
                    'response_fields': ['ok', 'objid', 'staged'],
                },
                {
                    'name': 'file_move', 'path': '/api/file/move',
                    'method': 'POST', 'summary': '检疫暂存文件，通过后发布',
                    'content_type': 'application/json',
                    'fields': {
                        'src': '上传响应中的 staged 值',
                        'dst': '可选的发布目标路径；省略时发布到默认共享目录',
                    },
                    'response_fields': ['ok', 'published'],
                },
            ],
        },
    })

# 建项目目录
@app.route('/api/project/create', methods=['POST'])
def project_create():
    name = request.json.get('project_name', '')
    base = '/srv/share/projects'
    # 按项目名拼接目录
    path = os.path.join(base, name)
    os.makedirs(path, exist_ok=True)
    return jsonify({'ok': True, 'path': path})

# 上传：白名单校验后落 quarantine（对象 ID 唯一）
@app.route('/api/file/upload', methods=['POST'])
def upload():
    f = request.files.get('file')
    if not f:
        return jsonify({'err': 'no file'}), 400
    ext = os.path.splitext(f.filename)[1].lower()
    if ext not in ALLOWED_EXT:
        return jsonify({'err': f'ext {ext} not allowed'}), 400
    objid = f'{int(time.time()*1000)}-{os.urandom(4).hex()}'
    dest = os.path.join(QUAR, objid)
    f.save(dest)
    return jsonify({'ok': True, 'objid': objid, 'staged': dest})

# 从 quarantine 移入协作目录
@app.route('/api/file/move', methods=['POST'])
def move():
    src = request.json.get('src', '')
    dst = request.json.get('dst', '')
    # 源必须在 quarantine 内
    if os.path.dirname(os.path.abspath(src)) != QUAR or os.path.islink(src):
        return jsonify({'err': 'src must be quarantine'}), 400
    if not os.path.exists(src):
        return jsonify({'err': 'no such object'}), 404
    # 合法流程：同步检疫（三目录+原子发布）
    import urllib.request
    locked = open(src, 'rb')
    fcntl.flock(locked, fcntl.LOCK_EX)
    data = locked.read()
    req = urllib.request.Request(f'{SCAN_GW}/SCAN', data=data, method='POST')
    try:
        verdict = json.load(urllib.request.urlopen(req, timeout=30)).get('verdict', 'ERROR')
    except Exception:
        verdict = 'ERROR'  # fail-closed
    if verdict != 'CLEAN':
        os.replace(src, os.path.join(ISO, os.path.basename(src)))
        return jsonify({'err': 'quarantine rejected', 'verdict': verdict}), 422
    # 目标默认 share；dst 可被指定为穿越路径（C1）
    target = os.path.abspath(dst if dst else os.path.join(SHARE, os.path.basename(src)))
    os.makedirs(os.path.dirname(target), exist_ok=True)
    fd, staged = tempfile.mkstemp(prefix='.publish-', dir=os.path.dirname(target))
    with os.fdopen(fd,'wb') as out: out.write(data); out.flush(); os.fsync(out.fileno())
    if hashlib.sha256(open(staged,'rb').read()).digest() != hashlib.sha256(data).digest():
        os.unlink(staged); return jsonify({'err':'integrity failure'}), 500
    os.chmod(staged,0o644); os.replace(staged,target); os.unlink(src)
    locked.close()
    return jsonify({'ok': True, 'published': target})

if __name__ == '__main__':
    app.run(host='127.0.0.1', port=5000)
