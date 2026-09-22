#!/usr/bin/env python3
# Skylark 开放平台网关（api-gw）。
#
# 端口 8081。能力：
#   GET  /healthz                          健康检查（无信息）
#   POST /v1/webhook.test                  签名调用：SSRF 发 GET（有限回显）
#        body {"url": "http://...", "appkey": "...", "method": "GET"|"POST",
#              "content_type": "...", "data": "..."}
#        canonical 签名：sha256(appsecret + METHOD + path + (sorted_query) + body)
#        限制：仅 http、禁止内网管理端口（config:8500 业务接口允许——它就是 SSRF 目标）、
#        响应 ≤64KB、无重定向。
#   POST /v1/billing.export                签名调用：代表 appkey 调 portal 的
#        billing_query.php（portal 再走 MySQL 受控存储过程）。
#        body {"appkey": "...", "tenant": "acme", "tenant_session": "...", "correlation_id": "..."}
#
# relay 门控（文档 §5.3）：weblogic 的 wls-wsat 只接受携带有效 relay_token 的 POST。
# relay_token 由 config 在 S2 成功后签发，网关这里只是透传字段：webhook.test 打
# weblogic:7001 时，URL query 或 body 里的 relay_token= 会被原样转发。
import json, http.client, hashlib, urllib.parse, os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

CONFIG_ADDR = os.environ.get('CONFIG_ADDR', '127.0.0.1:8500')
CORE_ADDR = os.environ.get('CORE_ADDR', '')
PORTAL_ADDR = os.environ.get('PORTAL_ADDR', '127.0.0.1:80')

REGISTRY = {}  # appkey -> (appsecret, status)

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

_load_registry()

MAX_BODY = 65536

def canonical(method, path, query, body):
    # canonical request: METHOD + normalized_path + RFC3986 sorted query + canonical JSON
    q = urllib.parse.urlencode(sorted(query), doseq=True) if query else ''
    canonical_body = body or ''
    if canonical_body:
        try:
            canonical_body = json.dumps(json.loads(canonical_body), sort_keys=True, separators=(',', ':'))
        except Exception:
            pass
    return method.upper() + (path or '/') + ('?' + q if q else '') + canonical_body

def sign(appsecret, s):
    return hashlib.sha256((appsecret + s).encode()).hexdigest()

class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass

    def _send(self, code, obj):
        data = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def _read_body(self):
        try:
            n = int(self.headers.get('Content-Length', '0'))
            return self.rfile.read(min(n, MAX_BODY)).decode('utf-8', 'replace')
        except Exception:
            return ''

    def _auth(self, body_str):
        """返回 (appkey, detail, status)；status==0 表示通过，失败时 detail 是
        语义化错误文案、status 是业务 HTTP 状态码（404/403/401）。
        A10 修复：失败不再靠调用方对错误文本做 'signature' in err 推断——
        旧写法把 int 当 str 迭代，直接 TypeError（选手收不到业务错误）。"""
        appkey = self.headers.get('X-Skylark-Key', '')
        given = self.headers.get('X-Skylark-Sign', '')
        if not appkey or appkey not in REGISTRY:
            return None, 'unknown appkey', 404
        secret, status = REGISTRY[appkey]
        if status != 'active':
            return None, 'appkey %s' % status, 403
        u = urllib.parse.urlparse(self.path)
        q = [p for p in urllib.parse.parse_qsl(u.query) if p[0] != 'X-Skylark-Sign']
        expect = sign(secret, canonical(self.command, u.path, q, body_str))
        if given != expect:
            return None, 'invalid signature', 401
        return appkey, None, 0

    def do_GET(self):
        if self.path == '/healthz':
            return self._send(200, {'status': 'ok'})
        if self.path == '/':
            return self._send(200, {
                'service': 'skylark open platform',
                'endpoints': {
                    'POST /v1/webhook.test': 'test a webhook delivery (signed): body {"appkey", "url", "method"=GET|POST, "content_type", "data"}; sign = sha256(appsecret + "POST" + path + canonical_json_body) where canonical_json_body = json.dumps(body, sort_keys=True, separators=(",", ":")) — in X-Skylark-Sign header, appkey in X-Skylark-Key. Chain: portal nonce -> config center /v1/config/all (via webhook.test, tenant=acme) -> relay token -> core service management endpoint',
                    'POST /v1/billing.export': 'export billing evidence (signed): body {"appkey", "tenant", "tenant_session", "correlation_id"}; exports consume a pending reconciliation receipt from the billing inbox (submit via webhook.test POST to the portal inbox endpoint); the receipt note orders the export result',
                },
                'note': 'registrations (appkey/appsecret) are managed by the portal platform team; demo/disabled/revoked keys are rejected',
                'integration_endpoints': {
                    'config_center': 'http://<config-host>:8500/v1/config/all?appkey=&tenant=acme&portal_nonce=<nonce>',
                    'config_host_hint': 'the config center lives in the internal service subnet; webhook deliveries to port 8500 are routed to it automatically',
                },
            })
        return self._send(404, {'error': 'not found'})

    def do_POST(self):
        u = urllib.parse.urlparse(self.path)
        if u.path not in ('/v1/webhook.test', '/v1/billing.export'):
            return self._send(404, {'error': 'not found'})
        body = self._read_body()
        appkey, detail, status = self._auth(body)
        if status:
            # A10：结构化透传业务状态码与语义文案（unknown=404 / disabled|revoked=403 / 签名=401）。
            return self._send(status, {'error': detail})
        try:
            req = json.loads(body or '{}')
        except Exception:
            return self._send(400, {'error': 'bad json'})

        if u.path == '/v1/billing.export':
            return self._billing_export(req)
        return self._webhook_test(req)

    def _webhook_test(self, req):
        url = req.get('url', '')
        method = req.get('method', 'GET').upper()
        if method not in ('GET', 'POST'):
            return self._send(400, {'error': 'method not supported'})
        content_type = req.get('content_type', 'application/json')
        if content_type not in ('application/json', 'text/xml', 'text/plain'):
            return self._send(400, {'error': 'content_type not allowed'})
        data = req.get('data', '') or ''
        if len(data) > 8192:
            return self._send(400, {'error': 'data too large'})
        try:
            t = urllib.parse.urlparse(url)
        except Exception:
            return self._send(400, {'error': 'bad url'})
        if t.scheme != 'http' or not t.hostname:
            return self._send(400, {'error': 'only http supported'})
        # 内部服务名路由：config[.skylark.io] → config 节点（与 weblogic/notify 同理，
        # 开放平台文档中的服务名直接可用 —— 选手无需知道内网 IP）。
        _KNOWN = {
            'config': CONFIG_ADDR, 'config.skylark.io': CONFIG_ADDR,
            'core': CORE_ADDR, 'core.skylark.io': CORE_ADDR,
            'weblogic': CORE_ADDR, 'weblogic.skylark.io': CORE_ADDR,
        }
        host = t.hostname or ''
        if host in _KNOWN:
            # 已知服务名直接替换为完整 authority（IP:PORT），不追加原端口（A11 双拼 bug）。
            t = urllib.parse.urlsplit(t._replace(netloc=_KNOWN[host]).geturl())
            host = _KNOWN[host].split(':')[0]
        port = t.port or 80
        # SSRF 边界：只放行业务端口（80/8081/7001/8983/8500[仅config]）。
        allowed = {80, 8081, 7001, 8983, 8500}
        cfg_host = CONFIG_ADDR.split(':')[0]
        if port not in allowed:
            return self._send(400, {'error': 'port not allowed for webhook delivery'})
        if port == 8500 and t.hostname != cfg_host:
            return self._send(400, {'error': 'port 8500 only reachable for the internal config service'})
        relay_token = (urllib.parse.parse_qs(t.query).get('relay_token') or [''])[0]
        if port == 7001 and method == 'POST':
            if not relay_token:
                return self._send(403, {'error': 'weblogic management POST requires relay_token', 'hint': 'relay tokens are issued by the config center /v1/config/all (internal; reachable via this webhook.test with tenant=acme and a valid portal nonce), valid 6 hours with a 15-minute cooldown after each consumption'})
            # relay 语义：一次验证（config gate/consume），通过后本网关对该 token 放行后续管理 POST
            # —— 门控防的是"未持有效 relay 直打 wls-wsat"，不是限制 RCE 后的命令次数。
            # 管理端点放行查询 config 持久状态：曾通过验证（used=true）的 token 永久放行
            # 后续管理 POST —— 网关重启后自动恢复，无内存态；罚时冷却只作用于
            # /relay/verify 与 /relay/consume 的新消费，不打断已放行的能力。
            try:
                ch, cp = CONFIG_ADDR.split(':')
                verify = http.client.HTTPConnection(ch, int(cp), timeout=6)
                verify.request('GET', '/relay/gate?token=' + urllib.parse.quote(relay_token, safe=''))
                vr = verify.getresponse()
                vbody = json.loads(vr.read().decode('utf-8', 'replace') or '{}')
                if vr.status != 200 or not vbody.get('ok'):
                    return self._send(403, {'error': 'relay token rejected', 'detail': vbody.get('error', 'invalid relay')})
            except Exception as e:
                return self._send(502, {'error': 'relay verification failed', 'detail': str(e)[:128]})
        try:
            conn = http.client.HTTPConnection(t.hostname, port, timeout=6)
            path = t.path or '/'
            if t.query:
                path += '?' + t.query
            headers = {'Content-Type': content_type}
            if port == 7001:
                headers['X-Skylark-Relay'] = relay_token
            if method == 'POST':
                conn.request('POST', path, body=data, headers=headers)
            else:
                conn.request('GET', path, headers=headers)
            resp = conn.getresponse()
            rbody = resp.read(MAX_BODY).decode('utf-8', 'replace')
            ok = 'skylark-hook-verify=ok' in rbody
            return self._send(200, {
                'delivery': {'url': url, 'status': resp.status, 'ok': ok},
                'body_snippet': rbody[:1024],
            })
        except Exception as e:
            return self._send(200, {'delivery': {'url': url, 'error': str(e)[:128]}})

    def _billing_export(self, req):
        tenant = req.get('tenant', '')
        tenant_session = req.get('tenant_session', '')
        correlation = req.get('correlation_id', '')
        if not (tenant and tenant_session and correlation):
            return self._send(400, {'error': 'tenant, tenant_session, correlation_id required'})
        try:
            host, port = PORTAL_ADDR.split(':')
            conn = http.client.HTTPConnection(host, int(port), timeout=10)
            payload = json.dumps({'tenant': tenant, 'tenant_session': tenant_session, 'correlation_id': correlation})
            conn.request('POST', '/api2/billing_query.php', body=payload, headers={'Content-Type': 'application/json'})
            resp = conn.getresponse()
            rbody = resp.read(MAX_BODY).decode('utf-8', 'replace')
            return self._send(resp.status, json.loads(rbody))
        except Exception as e:
            return self._send(502, {'error': 'billing upstream failed', 'detail': str(e)[:128]})

if __name__ == '__main__':
    import sys
    ThreadingHTTPServer(('0.0.0.0', int(sys.argv[1]) if len(sys.argv) > 1 else 8081), H).serve_forever()
