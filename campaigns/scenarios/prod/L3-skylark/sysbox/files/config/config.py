#!/usr/bin/env python3
# Skylark 配置中心（config）。端口 8500。只接受 api-gw 来源（防火墙）。
#
# 冷却契约（与题面一致，注意区分「授予能力」与「新消费」）：
#   - /relay/verify（换 receipt）：幂等、不消费——TTL 内任意时刻可重复调用，
#     每次返回同一 receipt；RCE 命令先 verify 拿 receipt、再 POST（gate 消费）
#     的顺序天然安全。TTL 过期后不再签发。
#   - /relay/gate、/relay/consume（管理 POST 放行 = 真正的"消费"）：每次消费后
#     15 分钟罚时冷却；冷却期内 gate 对该 token 幂等放行（曾通过验证 = 持久
#     能力，不打断推进中的 RCE 命令链）；冷却期满后的下一次 gate 视为新消费
#     重新计时 15 分钟。
#   - 总结：罚时作用于「重新触发门控校验的新消费」，verify 取回执不受影响。
#
# 端点：
#   GET /healthz                        健康检查（无信息）
#   GET /v1/config/all?appkey=&portal_nonce=&tenant=acme
#       组合验证：active appkey（本地副本）+ portal_nonce 有效（回调 portal
#       nonce_verify；nonce 消费后 15 分钟罚时冷却，期满可再签发）+ tenant=acme
#       → 返回 gateway-flag + relay_token。
#   GET /relay/verify?token=            weblogic（经 SSRF POST 打 wls-wsat 前后均可）
#       relay_token 校验：token 6 小时有效；幂等签发 receipt，不消费。
import json, os, secrets, hashlib, urllib.parse, http.client, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

GATEWAY_FLAG = os.environ.get('GATEWAY_FLAG', '')
PORTAL_ADDR = os.environ.get('PORTAL_ADDR', '127.0.0.1:80')
RELAY_KEY = os.environ.get('RELAY_KEY', '')
STATE_FILE = '/var/lib/skylark/state/relays.json'

# relay token 生命周期：签发后 6 小时有效（比赛窗口内充裕）；
# 消费（管理 POST 门控放行）后 15 分钟罚时冷却，期满自动恢复——
# 误用不再造成死路，代价是等待（verify 幂等不受影响，见文件头契约）。
RELAY_TTL = 6 * 3600
RELAY_COOLDOWN = 15 * 60

# api-gw registry 的本地副本（同源派生，静态写死由 HCL 注入环境变量）。
REGISTRY = {}
def _load_registry():
    try:
        with open('/opt/skylark/registry.txt') as f:
            for line in f:
                line = line.strip()
                if not line or line.startswith('#'):
                    continue
                parts = line.split(':')
                if len(parts) >= 3:
                    REGISTRY[parts[0]] = (':'.join(parts[1:-1]), parts[-1])
    except OSError:
        pass

RELAYS = {}
try:
    with open(STATE_FILE) as f:
        RELAYS = json.load(f)
except (OSError, ValueError):
    pass

def _save_relays():
    try:
        os.makedirs(os.path.dirname(STATE_FILE), exist_ok=True)
        tmp = STATE_FILE + '.tmp'
        with open(tmp, 'w') as f:
            json.dump(RELAYS, f)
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
        u = urllib.parse.urlparse(self.path)
        if u.path == '/healthz':
            return self._send(200, {'status': 'ok'})
        if u.path == '/v1/config/all':
            return self._config_all(urllib.parse.parse_qs(u.query))
        if u.path == '/relay/verify':
            return self._relay_verify(urllib.parse.parse_qs(u.query))
        if u.path == '/relay/consume':
            return self._relay_consume(urllib.parse.parse_qs(u.query))
        if u.path == '/relay/gate':
            return self._relay_gate(urllib.parse.parse_qs(u.query))
        return self._send(404, {'error': 'not found'})

    def _config_all(self, q):
        appkey = (q.get('appkey') or [''])[0]
        nonce = (q.get('portal_nonce') or [''])[0]
        tenant = (q.get('tenant') or [''])[0]
        if tenant != 'acme':
            return self._send(403, {'error': 'tenant mismatch', 'detail': 'config relay serves production tenant acme only'})
        _load_registry()
        if appkey not in REGISTRY:
            return self._send(404, {'error': 'unknown appkey'})
        secret, status = REGISTRY[appkey]
        if status != 'active':
            return self._send(403, {'error': 'appkey %s' % status})
        # portal_nonce 校验：回调 portal 的 nonce_verify（一次性消费）。
        if not nonce:
            return self._send(400, {'error': 'portal_nonce required'})
        try:
            host, port = PORTAL_ADDR.split(':')
            conn = http.client.HTTPConnection(host, int(port), timeout=6)
            conn.request('GET', '/api2/nonce_verify.php?appkey=%s&nonce=%s' % (appkey, urllib.parse.quote(nonce)))
            resp = conn.getresponse()
            body = json.loads(resp.read().decode())
            if resp.status != 200 or not body.get('ok'):
                return self._send(403, {'error': 'portal_nonce rejected', 'detail': body.get('detail', 'invalid nonce')})
        except Exception as e:
            return self._send(502, {'error': 'portal verify failed', 'detail': str(e)[:128]})
        # 全部通过 → gateway flag + relay token（6 小时有效；每次消费后 15 分钟罚时冷却）。
        relay = secrets.token_hex(16)
        RELAYS[relay] = {'used': False, 'expires': time.time() + RELAY_TTL}
        _save_relays()
        state_event('relay_issued', {'appkey': appkey, 'tenant': tenant})
        return self._send(200, {
            'ok': True,
            'gateway_flag': GATEWAY_FLAG,
            'relay_token': relay,
            'relay_note': 'valid 6 hours; after each consumption it enters a 15-minute cooldown (penalty) before it can be used again',
            # A11 修复：下一跳必须是网关路由白名单支持的服务名（config 内部服务名）。
            # 选手经 webhook.test（SSRF）向该地址发 GET 换 receipt；不能从 weblogic 直连。
            'internal': {'workflow_entry': 'http://config:8500/relay/verify', 'core_service': 'wls-wsat/CoordinatorPortType (POST only)'},
        })

    def _relay_status(self, token):
        """统一状态判定：返回 (entry, status)。

        status ∈ 'valid' | 'cooldown' | 'expired-unused' | 'expired-used' | 'unknown'：
        - used=True 且冷却未满 → 'cooldown'（verify/consume 429 + retry_after；
          gate 仍放行——曾通过验证是持久能力，罚时不打断推进中的链）。
        - 冷却期满 → 'valid'（可再次消费）。
        - TTL 已过：未消费 → 'expired-unused'（一切拒绝）；曾消费 → 'expired-used'
          （gate 放行——TTL 只约束新消费，不回收已放行的能力）。
        """
        entry = RELAYS.get(token)
        if entry is None:
            return None, 'unknown'
        if not isinstance(entry, dict):
            # 兼容旧状态文件的裸布尔值：视为一次消费；旧格式无 TTL，不设过期。
            entry = {'used': bool(entry), 'used_at': time.time(), 'expires': time.time() + 365 * 86400}
            RELAYS[token] = entry
        expired = time.time() > float(entry.get('expires', 0))
        if entry.get('used'):
            if expired:
                return entry, 'expired-used'
            if time.time() - float(entry.get('used_at', 0)) < RELAY_COOLDOWN:
                return entry, 'cooldown'
            return entry, 'valid'
        if expired:
            return entry, 'expired-unused'
        return entry, 'valid'

    def _relay_verify(self, q):
        """选手直调：校验有效性并签发 receipt（幂等、不消费 —— 消费在 gate/consume）。

        verify 是"读取回执"而非新消费：RCE 命令先 curl 本端点拿 receipt，
        随后管理 POST 经 gate 消费——顺序上 verify 不受 gate 冷却影响。
        TTL 过期（无论是否曾消费）不再签发新 receipt。
        """
        token = (q.get('token') or [''])[0]
        if not token:
            return self._send(400, {'error': 'token required'})
        entry, status = self._relay_status(token)
        if status == 'unknown':
            return self._send(403, {'error': 'unknown relay token'})
        if status in ('expired-unused', 'expired-used'):
            return self._send(403, {'error': 'relay token expired'})
        receipt = 'r1.%s.%s' % (token, hashlib.sha256((token + RELAY_KEY).encode()).hexdigest())
        state_event('receipt_issued', {'h': hashlib.sha256(token.encode()).hexdigest()[:12]})
        return self._send(200, {
            'ok': True,
            'relay': 'valid',
            'receipt': receipt,
            'note': 'receipt signs the approval workflow submission; the relay token itself is consumed by each core-service management POST and re-usable after a 15-minute cooldown',
            'next': 'workflow dispatch: POST the receipt to the approval service /workflow/submit (tenant=acme, workflow_seed from the core service gateway.properties, reachable only via the notify workflow service after the core-service dispatch)',
        })

    def _relay_gate(self, q):
        """网关管理端点门控查询：token 有效或冷却中均放行（曾通过验证即恢复语义）。"""
        token = (q.get('token') or [''])[0]
        if not token:
            return self._send(400, {'error': 'token required'})
        entry, status = self._relay_status(token)
        if status == 'unknown':
            return self._send(403, {'error': 'unknown relay token'})
        # 冷却中/已过期的曾消费 token 均放行：曾通过验证是持久能力，
        # 罚时只约束 verify/consume 的新消费，不打断推进中的 RCE 命令链。
        if status == 'expired-unused':
            return self._send(403, {'error': 'relay token expired'})
        # 冷却期满后的 gate 调用视为一次新消费（刷新 used_at，重新计时）；
        # 冷却期内幂等放行、不重置窗口。
        if status == 'valid':
            RELAYS[token] = {'used': True, 'used_at': time.time(), 'expires': entry.get('expires', time.time())}
            _save_relays()
        state_event('relay_gated', {'h': hashlib.sha256(token.encode()).hexdigest()[:12]})
        return self._send(200, {'ok': True, 'relay': 'accepted'})

    def _relay_consume(self, q):
        """显式消费（管理端点放行前的回调）：消费即进入 15 分钟罚时冷却。"""
        token = (q.get('token') or [''])[0]
        if not token:
            return self._send(400, {'error': 'token required'})
        entry, status = self._relay_status(token)
        if status == 'unknown':
            return self._send(403, {'error': 'unknown relay token'})
        if status in ('expired-unused', 'expired-used'):
            return self._send(403, {'error': 'relay token expired'})
        if status == 'cooldown':
            return self._send(429, {
                'error': 'relay token consumed; cooldown (penalty window)',
                'detail': 'the token can be consumed again 15 minutes after its last consumption',
                'retry_after': int(RELAY_COOLDOWN - (time.time() - float(entry.get('used_at', 0)))),
            })
        RELAYS[token] = {'used': True, 'used_at': time.time(), 'expires': entry.get('expires', time.time())}
        _save_relays()
        state_event('relay_consumed', {'h': hashlib.sha256(token.encode()).hexdigest()[:12]})
        return self._send(200, {'ok': True, 'relay': 'accepted'})

if __name__ == '__main__':
    import sys
    _load_registry()
    ThreadingHTTPServer(('0.0.0.0', int(sys.argv[1]) if len(sys.argv) > 1 else 8500), H).serve_forever()
