#!/usr/bin/env python3
# Skylark 审批服务（approval）。端口 8080。只接受 notify / api-gw 来源（防火墙）。
#
# 端点：
#   GET /healthz
#   POST /workflow/submit   body {"tenant":"acme","workflow_seed":"...","receipt":"<前项回执>"}
#       组合验证：tenant=acme + workflow_seed 正确（派生值） + receipt 是 weblogic
#       RCE 后从 notify 派发链带来的前项回执（= relay_token 的 sha256，即 P5 产物）
#       → 工单 pending→approved 原子转换 → 返回 workflow-flag + tenant_session + redis_auth。
#       receipt 每次成功提交后进入 15 分钟罚时冷却，期满可再次提交（误用不再死路）。
#   GET /session/verify?tenant_session=
#       （供排查；可重复验证，不消费——身份排查不应惩罚失误。）
import json, os, hashlib, secrets, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

WORKFLOW_FLAG = os.environ.get('WORKFLOW_FLAG', '')
WORKFLOW_SEED = os.environ.get('WORKFLOW_SEED', '')
REDIS_AUTH = os.environ.get('REDIS_AUTH', '')
RELAY_KEY = os.environ.get('RELAY_KEY', '')
STATE_FILE = '/var/lib/skylark/state/approval.json'

# receipt 罚时冷却：成功提交一次后 15 分钟内拒绝重复提交，期满自动恢复。
RECEIPT_COOLDOWN = 15 * 60

SESSIONS = {}
APPROVED = {}
try:
    with open(STATE_FILE) as f:
        saved = json.load(f)
        SESSIONS = saved.get('sessions', {})
        APPROVED = saved.get('approved', {})
except (OSError, ValueError):
    pass

def _save_state():
    try:
        os.makedirs(os.path.dirname(STATE_FILE), exist_ok=True)
        tmp = STATE_FILE + '.tmp'
        with open(tmp, 'w') as f:
            json.dump({'sessions': SESSIONS, 'approved': APPROVED}, f)
        os.replace(tmp, STATE_FILE)
    except OSError:
        pass

def state_event(action, extra):
    line = json.dumps({'ts': __import__('time').strftime('%Y-%m-%dT%H:%M:%SZ'), 'action': action, **extra})
    try:
        os.makedirs('/var/lib/skylark/state', exist_ok=True)
        with open('/var/lib/skylark/state/events.jsonl', 'a') as f:
            f.write(line + '\n')
    except OSError:
        pass

class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass

    def _send(self, code, obj):
        data = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path == '/healthz':
            return self._send(200, {'status': 'ok'})
        if self.path.startswith('/session/verify'):
            from urllib.parse import urlparse, parse_qs
            q = parse_qs(urlparse(self.path).query)
            ts = (q.get('tenant_session') or [''])[0]
            if not ts or ts not in SESSIONS:
                return self._send(403, {'error': 'unknown tenant session'})
            # 幂等可重验：验证是排查动作，不消费会话（丢响应可重查）。
            return self._send(200, {'ok': True, 'tenant': 'acme', 'session': ts})
        return self._send(404, {'error': 'not found'})

    def do_POST(self):
        if self.path != '/workflow/submit':
            return self._send(404, {'error': 'not found'})
        try:
            n = int(self.headers.get('Content-Length', '0'))
            req = json.loads(self.rfile.read(n) or b'{}')
        except Exception:
            return self._send(400, {'error': 'bad json'})

        tenant = req.get('tenant', '')
        seed = req.get('workflow_seed', '')
        receipt = req.get('receipt', '')

        if tenant != 'acme':
            return self._send(403, {'error': 'tenant not eligible', 'detail': 'approval workflow serves production tenant acme'})
        if not seed or seed != WORKFLOW_SEED:
            return self._send(403, {'error': 'workflow seed mismatch', 'detail': 'seed is distributed by the core service configuration'})
        if not receipt:
            return self._send(401, {'error': 'prior receipt required', 'detail': 'receipt = relay token digest from the gateway chain'})
        parts = receipt.split('.')
        if len(parts) != 3 or parts[0] != 'r1' or len(parts[1]) != 32 or len(parts[2]) != 64:
            return self._send(400, {'error': 'receipt format invalid'})
        token, digest = parts[1], parts[2]
        if any(c not in '0123456789abcdef' for c in token + digest):
            return self._send(400, {'error': 'receipt format invalid'})
        expected = hashlib.sha256((token + RELAY_KEY).encode()).hexdigest()
        if not secrets.compare_digest(digest, expected):
            return self._send(403, {'error': 'receipt provenance invalid', 'detail': 'receipt must be issued by config relay'})
        rhash = hashlib.sha256(receipt.encode()).hexdigest()
        last = APPROVED.get(rhash)
        if last is not None:
            elapsed = time.time() - float(last)
            if elapsed < RECEIPT_COOLDOWN:
                return self._send(429, {
                    'error': 'receipt in cooldown (penalty window)',
                    'detail': 'this receipt can be re-submitted 15 minutes after its last approval',
                    'retry_after': int(RECEIPT_COOLDOWN - elapsed),
                })
            # 冷却期满：同一 receipt 可再次提交（重新计时）。
            state_event('receipt_cooldown_reset', {'receipt_h': rhash[:12]})

        # 原子转换：pending → approved（记录本次消费时刻，即新一轮罚时起点）。
        APPROVED[rhash] = time.time()
        # 会话由本 assignment 的 workflow seed 绑定，避免仅凭 ts_ 前缀伪造。
        tenant_session = 'ts_' + hashlib.sha256((WORKFLOW_SEED + ':acme').encode()).hexdigest()[:32]
        SESSIONS[tenant_session] = False
        _save_state()

        state_event('approval_granted', {'tenant': tenant, 'receipt_h': rhash[:12]})

        return self._send(200, {
            'ok': True,
            'ticket': {'tid': 1001, 'tenant': 'acme', 'from': 'pending', 'to': 'approved'},
            'workflow_flag': WORKFLOW_FLAG,
            'tenant_session': tenant_session,
            'redis_auth': REDIS_AUTH,
            'note': 'redis_auth is the tenant cache credential; correlation material is stored under the acme namespace',
        })

if __name__ == '__main__':
    import sys
    ThreadingHTTPServer(('0.0.0.0', int(sys.argv[1]) if len(sys.argv) > 1 else 8080), H).serve_forever()
