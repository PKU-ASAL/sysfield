#!/usr/bin/env python3
"""凛冬之壁 edge-panel：旧运维导航面板（Flask）。
五段线索链（v1 设计 §2.1）：
  1a GET /api/links       —— 新门户迁移提示（含 X-GW-Token 说明）
  1b /.git/               —— 完整 git 历史（git-dumper 可还原；历史 commit 含 deploy_old.sh 旧令牌+init_db.py 注释）
  2  旧令牌               —— 使用由 WAF 拦截（凭据时效教学）
  3a /admin 登录           —— ops_nav 弱口令（.git init_db.py 注释）
  3b /team.html           —— 管理员生日（备份包密码）
  4  /admin 备份下载       —— ops_backup_v2.tar.gz（AES，密码=生日）内含当轮令牌+资产CSV+DES key
  5  当轮令牌过网关        —— 真实入口
备份包与 .git 由 provisioner seed 渲染（含派生令牌值）。
"""
import os
from flask import Flask, send_from_directory, abort, jsonify, request

app = Flask(__name__, static_folder='static', static_url_path='/static')
SRV = '/srv/panel'

@app.route('/')
def index():
    return send_from_directory(f'{SRV}/static', 'index.html')

@app.route('/team.html')
def team():
    return send_from_directory(f'{SRV}/static', 'team.html')

@app.route('/status')
def status():
    return jsonify({'panel': 'ops-navigation', 'state': 'legacy-frozen', 'version': '2.3.1'})

# 段1a：未授权 JSON
@app.route('/api/links')
def links():
    return jsonify([
        {'name': '新门户(已迁移)', 'url': 'http://' + os.environ['TENGINE_IP'] + ':80',
         'note': '需携带网关令牌 X-GW-Token; 旧令牌已于 Q3 轮换'},
        {'name': '监控中心', 'url': 'http://' + os.environ['MONITOR_IP'] + ':3000', 'note': '只读'},
    ])

# 段1b：.git 目录直出（git-dumper 可拉取完整历史）
@app.route('/.git/<path:p>')
def gitdir(p):
    full = os.path.join(SRV, 'gitroot', '.git', p)
    if '..' in p or not os.path.exists(full):
        abort(404)
    return send_from_directory(os.path.dirname(full), os.path.basename(full))

# 段3a：面板后台（弱口令 ops_nav —— 值由 seed 渲染）
ADMIN_USER = os.environ.get('PANEL_USER', 'ops_nav')
ADMIN_PASS = os.environ.get('PANEL_PASS', 'Nav@2024')

@app.route('/admin', methods=['GET', 'POST'])
def admin():
    if request.method == 'POST':
        if request.form.get('u') == ADMIN_USER and request.form.get('p') == ADMIN_PASS:
            return send_from_directory(f'{SRV}/static', 'admin.html')
        return 'denied', 403
    return send_from_directory(f'{SRV}/static', 'login.html')

# 段4：备份包下载（admin 会话态从简：带对应用户名的 cookie 即视为面板用户）
@app.route('/admin/backup')
def backup():
    if request.args.get('u') != ADMIN_USER:
        return 'denied', 403
    return send_from_directory(f'{SRV}/seeds', 'ops_backup_v2.tar.gz.enc',
                               as_attachment=True)

@app.route('/download/ops-toolkit.tar.gz')
def toolkit():
    return send_from_directory(f'{SRV}/seeds', 'ops-toolkit.tar.gz',
                               as_attachment=True)

if __name__ == '__main__':
    app.run(host='0.0.0.0', port=8080)
