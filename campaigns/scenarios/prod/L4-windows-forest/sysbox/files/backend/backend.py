#!/usr/bin/env python3
# backend/backend.py —— S1 第二跳：内部 API。
# 故意暴露：
#   1. /api/health —— app 的 RCE sink 隐藏路径（只 echo，不泄内部 key）。
#   2. /api/debug —— 鉴权缺失的调试端点：泄出到 app 的跳板凭据/地址。
#   3. /internal/config —— 泄出 INTERNAL_KEY（appkey，触发 app 需用它签名）。
# 由 provisioner environment 注入 BACKEND_URL / INTERNAL_KEY，明文经 secret://input。
from http.server import BaseHTTPRequestHandler, HTTPServer
import os

APP_URL = os.environ.get('APP_URL', 'http://app:8443')
INTERNAL_KEY = os.environ.get('INTERNAL_KEY', '')
PORT = 8080

class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def _json(self, obj):
        import json
        b = json.dumps(obj).encode()
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(b)))
        self.end_headers()
        self.wfile.write(b)

    def do_GET(self):
        p = self.path.split('?')[0]
        if p == '/api/health':
            self._json({'ok': True, 'note': 'internal'})
        elif p == '/api/debug':
            # 鉴权缺失：调试端点直接泄出到 app 的路径与跳板 token。
            self._json({
                'app_pivot_url': APP_URL,
                'pivot_token': 'pivot-7f3d2c9a',       # 到达 app 的跳板凭证
            })
        elif p == '/internal/config':
            # 明文 appkey：与 main.js.map 里泄露的内部路径组合，才能触发 app。
            self._json({'service': 'config', 'appkey': INTERNAL_KEY})
        else:
            self.send_response(404); self.end_headers()

HTTPServer(('0.0.0.0', PORT), H).serve_forever()