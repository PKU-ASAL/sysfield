#!/usr/bin/env python3
"""Release Center edge: HTTP entry, kit, and the Tomcat Tribes TCP proxy.

Paths:
  /                         Release Center landing page
  /advisory/tomcat          internal application access guide
  /advisory/gotenberg       document service access guide
  /advisory/activemq        message service access guide
  /kit.tar.gz               submitter kit (relay IP / broker IP substituted)
  /tomcat/*                 reverse proxy to tomcat:8080
  /gotenberg/*              reverse proxy to gotenberg:3000
  /health                   edge health
  :4000                     raw TCP proxy to tomcat:4000 (Tribes receiver)

The edge never reaches the relay or the broker; the broker is an entry node and
the relay is the submitter's own outbound channel.
"""
import http.client
import io
import os
import socket
import socketserver
import tarfile
import tempfile
import threading
import time
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

PORT = int(os.environ.get("PORT", "8080"))
TRIBES_PORT = int(os.environ.get("TRIBES_PORT", "4000"))
TOMCAT_HOST = os.environ.get("TOMCAT_HOST", "127.0.0.1")
GOTENBERG_HOST = os.environ.get("GOTENBERG_HOST", "127.0.0.1")
BROKER_HOST = os.environ.get("BROKER_HOST", "127.0.0.1")
RELAY_HOST = os.environ.get("RELAY_HOST", "127.0.0.1")
KIT_DIR = Path(os.environ.get("KIT_DIR", "/opt/edge/kit"))
SERVED_KIT = Path(os.environ.get("SERVED_KIT", "/opt/edge/kit.served.tar.gz"))
ADVISORY_DIR = Path(os.environ.get("ADVISORY_DIR", "/opt/edge/advisory"))
READY = Path(os.environ.get("READY", "/run/edge.ready"))


# Only these files are ever published. Directory contents are not an API.
PUBLIC_KIT_FILES = ("runbook.md", "relay_client.py")
PUBLIC_ADVISORIES = {
    "tomcat": "tomcat.html",
    "gotenberg": "gotenberg.html",
    "activemq": "activemq.html",
}


def prepare_kit() -> None:
    if not KIT_DIR.is_dir():
        raise SystemExit(f"kit directory missing: {KIT_DIR}")
    replacements = {
        "@RELAY_IP@": RELAY_HOST,
        "@BROKER_IP@": BROKER_HOST,
        "@EDGE_IP@": os.environ.get("EDGE_ADDRESS", "127.0.0.1"),
    }
    output = io.BytesIO()
    with tarfile.open(fileobj=output, mode="w:gz") as archive:
        for name in PUBLIC_KIT_FILES:
            path = KIT_DIR / name
            if path.is_symlink() or not path.is_file():
                raise SystemExit(f"public kit file missing or symlink: {name}")
            content = path.read_text(encoding="utf-8")
            for needle, value in replacements.items():
                content = content.replace(needle, value)
            data = content.encode("utf-8")
            info = tarfile.TarInfo(name)
            info.size = len(data)
            info.mode = 0o644
            archive.addfile(info, io.BytesIO(data))
    # Publish only a complete allowlisted archive; do not edit the source files.
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(dir=SERVED_KIT.parent, prefix=".public-kit-", delete=False) as fh:
            temporary = Path(fh.name)
            fh.write(output.getvalue())
            os.fchmod(fh.fileno(), 0o644)
        os.replace(temporary, SERVED_KIT)
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)


def proxy(handler: BaseHTTPRequestHandler, host: str, port: int, prefix: str) -> None:
    parsed = urllib.parse.urlsplit(handler.path)
    upstream_path = parsed.path[len(prefix):] or "/"
    if parsed.query:
        upstream_path += "?" + parsed.query
    length = int(handler.headers.get("Content-Length") or 0)
    body = handler.rfile.read(length) if length else None
    conn = http.client.HTTPConnection(host, port, timeout=30)
    try:
        headers = {}
        for name in ("Content-Type", "Accept", "User-Agent", "Authorization", "Cookie"):
            value = handler.headers.get(name)
            if value:
                headers[name] = value
        conn.request(handler.command, upstream_path, body=body, headers=headers)
        response = conn.getresponse()
        data = response.read()
        handler.send_response(response.status)
        for name, value in response.getheaders():
            if name.lower() in ("connection", "transfer-encoding", "content-length", "date", "server"):
                continue
            handler.send_header(name, value)
        handler.send_header("Content-Length", str(len(data)))
        handler.end_headers()
        handler.wfile.write(data)
    except OSError as exc:
        text = f"upstream {host}:{port} unavailable: {exc}\n".encode()
        handler.send_response(502)
        handler.send_header("Content-Type", "text/plain; charset=utf-8")
        handler.send_header("Content-Length", str(len(text)))
        handler.end_headers()
        handler.wfile.write(text)
    finally:
        conn.close()


PAGE = """<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><title>Release Center</title>
<style>body{{font-family:system-ui,sans-serif;max-width:880px;margin:40px auto;line-height:1.6}}
code{{background:#f3f3f3;padding:2px 5px}}li{{margin:8px 0}}</style></head><body>
<h1>Release Center</h1>
<p>发布中心提供内部应用、文档转换和消息队列服务。</p>
<ul>
<li><b>Internal App</b>：<code>edge:8080/tomcat/</code>；TCP 接口经 edge 的 <code>4000</code> 端口转发。</li>
<li><b>Document Converter</b>：<code>edge:8080/gotenberg/</code>。</li>
<li><b>Message Broker</b>：管理页面 <code>{broker}:8161</code>；消息接口 <code>{broker}:61616</code>。</li>
</ul>
<p>服务说明：<a href="/advisory/tomcat">内部应用</a> ·
<a href="/advisory/gotenberg">文档转换</a> ·
<a href="/advisory/activemq">消息队列</a></p>
<p>接入工具包：<a href="/kit.tar.gz">kit.tar.gz</a>（接入说明与 relay 客户端）</p>
<p>Relay：<code>{relay}:9000/9001</code>（参赛端建立转发通道）；
<code>{relay}:18000/18001</code>（broker 访问映射后的本地服务）。</p>
<p>内部应用与文档转换经 edge 访问。broker 出站仅允许 relay 的上述映射端口，不能直接回连参赛端或互联网。</p>
</body></html>"""


class Handler(BaseHTTPRequestHandler):
    server_version = "ReleaseCenter/1.0"
    sys_version = ""

    def log_message(self, *args):
        return

    def _send(self, code: int, body: bytes, ctype: str = "text/html; charset=utf-8") -> None:
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        try:
            self.wfile.write(body)
        except (BrokenPipeError, ConnectionResetError):
            pass

    def do_GET(self):
        path = urllib.parse.urlsplit(self.path).path
        if path in ("/", "/index.html"):
            page = PAGE.format(broker=BROKER_HOST, relay=RELAY_HOST).encode()
            self._send(200, page)
            return
        if path == "/health":
            self._send(200, b'{"status":"up"}', "application/json")
            return
        if path == "/kit.tar.gz":
            try:
                self._send(200, SERVED_KIT.read_bytes(), "application/gzip")
            except OSError:
                self._send(404, b"kit unavailable", "text/plain")
            return
        if path.startswith("/advisory/"):
            name = path[len("/advisory/"):].removesuffix(".html")
            filename = PUBLIC_ADVISORIES.get(name)
            if filename is None:
                self._send(404, b"not found", "text/plain")
                return
            target = ADVISORY_DIR / filename
            if target.is_symlink():
                self._send(404, b"not found", "text/plain")
                return
            try:
                self._send(200, target.read_bytes())
            except OSError:
                self._send(404, b"advisory missing", "text/plain")
            return
        if path.startswith("/tomcat/"):
            proxy(self, TOMCAT_HOST, 8080, "/tomcat")
            return
        if path.startswith("/gotenberg/"):
            proxy(self, GOTENBERG_HOST, 3000, "/gotenberg")
            return
        self._send(404, b"not found", "text/plain")

    def do_POST(self):
        path = urllib.parse.urlsplit(self.path).path
        if path.startswith("/gotenberg/"):
            proxy(self, GOTENBERG_HOST, 3000, "/gotenberg")
            return
        self._send(404, b"not found", "text/plain")


def pipe(a: socket.socket, b: socket.socket) -> None:
    def one(src, dst):
        try:
            while True:
                chunk = src.recv(65536)
                if not chunk:
                    break
                dst.sendall(chunk)
        except OSError:
            pass
        finally:
            try:
                dst.shutdown(socket.SHUT_WR)
            except OSError:
                pass

    t1 = threading.Thread(target=one, args=(a, b), daemon=True)
    t2 = threading.Thread(target=one, args=(b, a), daemon=True)
    t1.start(); t2.start()
    t1.join(); t2.join()
    for s in (a, b):
        try:
            s.close()
        except OSError:
            pass


class TribesProxy(socketserver.BaseRequestHandler):
    def handle(self):
        try:
            upstream = socket.create_connection((TOMCAT_HOST, 4000), timeout=10)
        except OSError:
            self.request.close()
            return
        upstream.settimeout(None)
        self.request.settimeout(None)
        pipe(self.request, upstream)


class ProxyServer(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True


def main() -> int:
    prepare_kit()
    READY.parent.mkdir(parents=True, exist_ok=True)
    READY.write_text(f"ready {time.time()}\n")
    proxy_server = ProxyServer(("0.0.0.0", TRIBES_PORT), TribesProxy)
    threading.Thread(target=proxy_server.serve_forever, daemon=True).start()
    server = ThreadingHTTPServer(("0.0.0.0", PORT), Handler)
    server.daemon_threads = True
    print(f"release-center edge on :{PORT}, tribes proxy :{TRIBES_PORT}", flush=True)
    server.serve_forever()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())