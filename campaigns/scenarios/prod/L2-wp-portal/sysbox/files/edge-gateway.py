#!/usr/bin/env python3
"""Legacy portal gateway: landing page plus a reverse proxy to the legacy app.

The portal address is injected through PORTAL_HOST; the internal ops console
address through OPS_HOST.  Both change per team subnet, so the service never
guesses an address.

/legacy/* is proxied to the portal with the /legacy prefix stripped, keeping the
rest of the path, the query string, the request body and all end-to-end headers.
That is what lets a contestant deliver a wp2shell request to the portal exactly
as if it were sent directly.
"""

import http.client
import http.server
import os
import urllib.parse

PORTAL_HOST = os.environ.get("PORTAL_HOST", "127.0.0.1")
PORTAL_PORT = 8080
OPS_HOST = os.environ.get("OPS_HOST", "")
OPS_PORT = 5000
HOP_BY_HOP = ("host", "connection", "content-length", "transfer-encoding")

# WordPress emits absolute paths (/wp-admin/, /wp-content/, ...) that lose the
# /legacy prefix after a redirect.  Proxy those application paths as well so the
# site keeps working behind the gateway; every request still arrives from edge.
PORTAL_PREFIXES = (
    "/legacy", "/wp-admin", "/wp-content", "/wp-includes", "/wp-json",
    "/wp-login.php", "/wp-cron.php", "/wp-signup.php", "/wp-activate.php",
    "/wp-trackback.php", "/wp-comments-post.php", "/xmlrpc.php",
    "/feed", "/comments", "/wp-links-opml.php", "/wp-mail.php",
)


def landing() -> bytes:
    ops_item = ""
    if OPS_HOST:
        ops_item = (f'<li><a href="/ops">内部运维网关 (OpsFlow)</a>'
                    f'<span class="hint">migration window</span></li>')
    return f"""<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8">
<title>Legacy Portal Gateway</title>
<style>
 body{{margin:0;background:#0f1420;color:#dbe4f3;font:14px/1.7 -apple-system,"Segoe UI","PingFang SC",sans-serif}}
 .wrap{{max-width:760px;margin:0 auto;padding:64px 28px}}
 h1{{font-size:24px;margin:0 0 8px}}
 p.sub{{color:#8b9ab3;margin:0 0 28px}}
 ul{{list-style:none;padding:0;display:grid;gap:12px}}
 li{{background:#151d2e;border:1px solid #223049;border-radius:10px;padding:14px 16px;display:flex;justify-content:space-between;align-items:center}}
 a{{color:#7fb0ff;text-decoration:none;font-weight:600}}
 a:hover{{text-decoration:underline}}
 .hint{{color:#5f7391;font-size:12px}}
 footer{{margin-top:36px;color:#5f7391;font-size:12px}}
</style></head><body><div class="wrap">
<h1>Legacy Portal Gateway</h1>
<p class="sub">内部入口网关。迁移期间仅保留以下入口。</p>
<ul>
 <li><a href="/legacy/">Legacy 门户</a><span class="hint">/legacy/</span></li>
 {ops_item}
</ul>
<footer>edge-gw-01 · build 2026.11</footer>
</div></body></html>""".encode("utf-8")


def read_body(resp) -> bytes:
    """Read a response body, tolerating a truncated stream."""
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
    protocol_version = "HTTP/1.1"

    def do_GET(self):
        self._route()

    def do_POST(self):
        self._route()

    def do_HEAD(self):
        self._route()

    def _route(self):
        if self.command in ("GET", "HEAD") and self.path in ("/", "/index.html"):
            self._serve_landing()
            return
        if self.command == "GET" and self.path in ("/ops", "/ops/"):
            self._redirect_ops()
            return
        if any(self.path.startswith(p) for p in PORTAL_PREFIXES):
            self._proxy()
            return
        self._notfound()

    def _serve_landing(self):
        body = landing()
        self.send_response(200)
        self.send_header("content-type", "text/html; charset=utf-8")
        self.send_header("content-length", str(len(body)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def _redirect_ops(self):
        if not OPS_HOST:
            self._notfound()
            return
        self.send_response(302)
        self.send_header("location", f"http://{OPS_HOST}:{OPS_PORT}/")
        self.send_header("content-length", "0")
        self.end_headers()

    def _notfound(self):
        body = b"not found\n"
        self.send_response(404)
        self.send_header("content-type", "text/plain")
        self.send_header("content-length", str(len(body)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def _proxy(self):
        parsed = urllib.parse.urlsplit(self.path)
        if parsed.path == "/legacy" or parsed.path.startswith("/legacy/"):
            target = parsed.path[len("/legacy"):] or "/"
        else:
            target = parsed.path or "/"
        if parsed.query:
            target += "?" + parsed.query

        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length) if length > 0 else None
        headers = {k: v for k, v in self.headers.items()
                   if k.lower() not in HOP_BY_HOP}

        conn = http.client.HTTPConnection(PORTAL_HOST, PORTAL_PORT, timeout=20)
        try:
            conn.request(self.command, target, body=body, headers=headers)
            resp = conn.getresponse()
            data = read_body(resp)
            self.send_response(resp.status)
            for key, value in resp.getheaders():
                if key.lower() in ("connection", "transfer-encoding", "content-length"):
                    continue
                self.send_header(key, value)
            self.send_header("content-length", str(len(data)))
            self.end_headers()
            if self.command != "HEAD":
                self.wfile.write(data)
        except OSError:
            msg = b"bad gateway\n"
            self.send_response(502)
            self.send_header("content-type", "text/plain")
            self.send_header("content-length", str(len(msg)))
            self.end_headers()
            if self.command != "HEAD":
                self.wfile.write(msg)
        finally:
            conn.close()

    def log_message(self, *args):
        return


def make_server(address):
    srv = http.server.ThreadingHTTPServer(address, GatewayHandler)
    srv.daemon_threads = True
    return srv


if __name__ == "__main__":
    make_server(("0.0.0.0", 8080)).serve_forever()