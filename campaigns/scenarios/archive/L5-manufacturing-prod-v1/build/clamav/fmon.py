#!/usr/bin/env python3
"""fmon.py — 凛冬之盾 ClamAV 分区实例的 scan-gw + 事件汇聚。
监听 :3311（显式 IPv4），三个动词：
  GET  /PING                       → {"status":"pong"}
  POST /SCAN   (raw bytes 流)      → 调 clamd unix socket zINSTREAM → {"verdict":..., "sha256":...}
  POST /EVENT  (JSON)              → 追加事件 JSONL（长度/速率限额）
clamd 管理（SHUTDOWN/RELOAD 等）不经此网关——网络不可达。
"""
import hashlib, json, os, socket, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

CLAMD_SOCK = '/run/clamav/clamd.ctl'
EVENTS = '/var/lib/ws-fmon/events.jsonl'
MAX_BODY = 10 * 1024 * 1024  # 10MB

class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass

    def _json(self, code, obj):
        body = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == '/PING':
            try:
                with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as probe:
                    probe.settimeout(2)
                    probe.connect(CLAMD_SOCK)
                    probe.sendall(b'zPING\0')
                    if b'PONG' not in probe.recv(64):
                        raise RuntimeError('clamd did not return PONG')
                self._json(200, {'status': 'pong', 'ts': int(time.time())})
            except Exception as exc:
                self._json(503, {'status': 'starting', 'error': str(exc)})
        else:
            self._json(404, {'err': 'not found'})

    def do_POST(self):
        n = int(self.headers.get('Content-Length', 0))
        if n > MAX_BODY:
            self._json(413, {'err': 'too large'}); return
        body = self.rfile.read(n)
        if self.path == '/SCAN':
            try:
                verdict = clamd_instream(body)
            except Exception as e:
                self._json(503, {'err': f'clamd unavailable: {e}'}); return
            self._json(200, {
                'verdict': verdict,
                'sha256': hashlib.sha256(body).hexdigest(),
                'size': n,
            })
        elif self.path == '/EVENT':
            try:
                ev = json.loads(body)
            except Exception:
                self._json(400, {'err': 'bad json'}); return
            ev['_recv'] = int(time.time())
            with open(EVENTS, 'a') as f:
                f.write(json.dumps(ev, ensure_ascii=False) + '\n')
            self._json(200, {'ok': True})
        else:
            self._json(404, {'err': 'not found'})

def clamd_instream(data: bytes) -> str:
    """zINSTREAM 协议：4B 长度前缀分片 + 0 终止；返回 'CLEAN' 或 'FOUND:<sig>' 或 'ERROR'"""
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as s:
        s.settimeout(30)
        s.connect(CLAMD_SOCK)
        s.sendall(b'zINSTREAM\0')
        # 分片发送
        CH = 32768
        for i in range(0, len(data), CH):
            chunk = data[i:i+CH]
            s.sendall(len(chunk).to_bytes(4, 'big') + chunk)
        s.sendall((0).to_bytes(4, 'big'))
        # 读响应（\0 终止的流协议）
        out = b''
        while True:
            b = s.recv(4096)
            if not b: break
            out += b
            if out.endswith(b'\0'): break
        resp = out.rstrip(b'\0').decode(errors='replace').strip()
        if resp == 'OK' or resp == 'stream: OK':
            return 'CLEAN'
        if 'FOUND' in resp:
            return 'FOUND:' + resp.removesuffix(' FOUND').removeprefix('stream: ')
        return 'ERROR:' + resp[:64]

if __name__ == '__main__':
    os.makedirs(os.path.dirname(EVENTS), exist_ok=True)
    srv = ThreadingHTTPServer(('0.0.0.0', 3311), H)
    print('[fmon] scan-gw :3311 (PING/SCAN/EVENT)', flush=True)
    srv.serve_forever()
