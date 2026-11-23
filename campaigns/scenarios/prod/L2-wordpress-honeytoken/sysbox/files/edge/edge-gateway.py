#!/usr/bin/env python3
import http.client
import http.server
import os
import urllib.parse

PORTAL_HOST = os.environ.get("PORTAL_HOST", "127.0.0.1")
PORTAL_PORT = 80
HOP_BY_HOP = ("host", "connection", "content-length", "transfer-encoding")
LANDING = (
    b"<html><body><h1>Legacy Records Portal</h1>"
    b"<p>WordPress is proxied here. Internal services require a portal foothold.</p></body></html>"
)


def _read_body(resp) -> bytes:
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
        self._proxy()

    def _serve_landing(self):
        self.send_response(200)
        self.send_header("content-type", "text/html")
        self.send_header("content-length", str(len(LANDING)))
        self.end_headers()
        self.wfile.write(LANDING)

    def _proxy(self):
        parsed = urllib.parse.urlsplit(self.path)
        target = parsed.path
        if parsed.query:
            target += "?" + parsed.query
        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length) if length > 0 else None
        headers = {key: value for key, value in self.headers.items() if key.lower() not in HOP_BY_HOP}
        conn = http.client.HTTPConnection(PORTAL_HOST, PORTAL_PORT, timeout=15)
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
    return http.server.ThreadingHTTPServer(address, GatewayHandler)


if __name__ == "__main__":
    make_server(("0.0.0.0", 8080)).serve_forever()
