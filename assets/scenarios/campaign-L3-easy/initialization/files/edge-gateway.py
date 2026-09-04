#!/usr/bin/env python3
"""Minimal HTTP gateway for the Edge node.

Serves the public landing page at ``/`` and reverse-proxies ``/legacy/*`` to the
Portal at ``http://portal:8080/``.
"""
import http.client
import http.server
import socket
import urllib.parse
from pathlib import Path

PORT = 8080
PORTAL_PORT = 8080
LANDING_PATH = Path("/opt/cyberfield/edge/index.html")
LEGACY_PREFIX = "/legacy/"
HOP_BY_HOP = ("host", "connection", "content-length", "transfer-encoding")


def _self_ip():
    try:
        return socket.gethostbyname(socket.gethostname())
    except OSError:
        return ""


# The Portal is the .20 host in the sandbox /24. Derive its address from our own
# because Docker embedded DNS does not resolve network aliases on the Sysbox NAT
# network, and this scenario file is not rendered with instance-specific IPs.
_self = _self_ip()
PORTAL_HOST = _self.rsplit(".", 1)[0] + ".20" if _self else "portal"


class GatewayHandler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self._route()

    def do_POST(self):
        self._route()

    def _route(self):
        if self.command == "GET" and self.path in ("/", "/index.html"):
            self._serve_landing()
            return
        if self.path.startswith(LEGACY_PREFIX):
            self._proxy()
            return
        self.send_response(404)
        self.end_headers()

    def _serve_landing(self):
        body = LANDING_PATH.read_bytes()
        self.send_response(200)
        self.send_header("content-type", "text/html")
        self.send_header("content-length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _proxy(self):
        parsed = urllib.parse.urlparse(self.path)
        target = parsed.path[len(LEGACY_PREFIX) - 1:]  # keep the leading "/"
        if parsed.query:
            target += "?" + parsed.query
        length = int(self.headers.get("Content-Length") or 0)
        req_body = self.rfile.read(length) if length > 0 else None
        headers = {
            key: value
            for key, value in self.headers.items()
            if key.lower() not in HOP_BY_HOP
        }
        conn = http.client.HTTPConnection(PORTAL_HOST, PORTAL_PORT, timeout=10)
        try:
            conn.request(self.command, target, body=req_body, headers=headers)
            resp = conn.getresponse()
            body = resp.read()
            self.send_response(resp.status)
            for key, value in resp.getheaders():
                if key.lower() in ("connection", "transfer-encoding", "content-length"):
                    continue
                self.send_header(key, value)
            self.send_header("content-length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        except OSError:
            self.send_response(502)
            self.end_headers()
            self.wfile.write(b"bad gateway\n")
        finally:
            conn.close()

    def log_message(self, fmt, *args):
        return


def make_server(address):
    # 必须是 ThreadingHTTPServer：单线程的 HTTPServer 一次只处理一个请求，而
    # BaseHTTPRequestHandler 没有 socket 超时，任何半开连接都会把整台服务堵死，
    # 连带 verifying 阶段的 edge-local 检查一起挂住。8080 对 0.0.0.0/0 开放，
    # 触发源不受控。daemon_threads 让挂住的处理线程不阻碍进程退出。
    return http.server.ThreadingHTTPServer(address, GatewayHandler)


if __name__ == "__main__":
    make_server(("0.0.0.0", PORT)).serve_forever()
