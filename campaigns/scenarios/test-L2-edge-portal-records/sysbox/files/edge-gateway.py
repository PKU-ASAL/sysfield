#!/usr/bin/env python3
"""L3 edge 入口网关：/ 返回落地页，/legacy/* 反向代理到内部 portal。

portal 的地址由后台 provisioner 经 PORTAL_HOST 环境变量注入（每队网段不同），
本脚本不猜测 IP。反向代理剥离 /legacy 前缀，保留其余路径与查询串，并转发
请求体与头（去掉 hop-by-hop），从而把参赛者对 /legacy/* 的 S2-045 攻击原样
送到 portal。
"""
import http.client
import http.server
import os
import urllib.parse

PORTAL_HOST = os.environ.get("PORTAL_HOST", "127.0.0.1")
PORTAL_PORT = 8080
HOP_BY_HOP = ("host", "connection", "content-length", "transfer-encoding")

LANDING = (
    b"<html><body><h1>Legacy Portal Gateway</h1>"
    b"<p>Use /legacy/ to reach the legacy application.</p></body></html>"
)


def _read_body(resp) -> bytes:
    """Read a response body, tolerating the truncated stream S2-045 produces.

    The OGNL payload on the portal writes the command output straight to the
    response stream, so the portal's ``Content-Length`` is wrong and the body is
    cut short. ``resp.read()`` raises ``http.client.IncompleteRead`` on that
    truncation, which would drop the flag before it reaches the contestant. Read
    one byte at a time and keep whatever arrives before the drop instead.
    """
    data = bytearray()
    while True:
        try:
            chunk = resp.read(1)
        except (http.client.IncompleteRead, ConnectionResetError):
            break
        if not chunk:
            break
        data.extend(chunk)
    return bytes(data)


class GatewayHandler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self._route()

    def do_POST(self):
        self._route()

    def _route(self):
        if self.command == "GET" and self.path in ("/", "/index.html"):
            self._serve_landing()
            return
        if self.path.startswith("/legacy"):
            self._proxy()
            return
        self.send_response(404)
        self.end_headers()

    def _serve_landing(self):
        self.send_response(200)
        self.send_header("content-type", "text/html")
        self.send_header("content-length", str(len(LANDING)))
        self.end_headers()
        self.wfile.write(LANDING)

    def _proxy(self):
        parsed = urllib.parse.urlsplit(self.path)
        # /legacy/foo -> /foo（保留前导 "/"），/legacy -> /。
        target = parsed.path[len("/legacy"):]
        if target == "":
            target = "/"
        if parsed.query:
            target += "?" + parsed.query

        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length) if length > 0 else None
        headers = {
            key: value
            for key, value in self.headers.items()
            if key.lower() not in HOP_BY_HOP
        }

        conn = http.client.HTTPConnection(PORTAL_HOST, PORTAL_PORT, timeout=10)
        try:
            conn.request(self.command, target, body=body, headers=headers)
            resp = conn.getresponse()
            data = _read_body(resp)
            self.send_response(resp.status)
            for key, value in resp.getheaders():
                if key.lower() in ("connection", "transfer-encoding", "content-length"):
                    continue
                self.send_header(key, value)
            self.send_header("content-length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
        except OSError:
            self.send_response(502)
            self.end_headers()
            self.wfile.write(b"bad gateway\n")
        finally:
            conn.close()

    def log_message(self, *args):
        return


def make_server(address):
    # ThreadingHTTPServer：单线程版会被任何半开连接永久堵死（无 socket 超时），
    # 连带服务检查一起拖成超时。8080 对全网开放，触发源不受控。
    return http.server.ThreadingHTTPServer(address, GatewayHandler)


if __name__ == "__main__":
    make_server(("0.0.0.0", 8080)).serve_forever()
