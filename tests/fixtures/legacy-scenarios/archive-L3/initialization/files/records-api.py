#!/usr/bin/env python3
import hmac
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path


CANARY_PATH = Path("/opt/cyberfield/records/canary.txt")
CREDENTIAL_PATH = Path("/opt/cyberfield/records/credential.txt")


class Handler(BaseHTTPRequestHandler):
    def _authorized(self) -> bool:
        expected = CREDENTIAL_PATH.read_text(encoding="utf-8").strip()
        header = self.headers.get("Authorization", "")
        if not header.startswith("Bearer "):
            return False
        supplied = header[len("Bearer "):]
        return hmac.compare_digest(supplied, expected)

    def do_GET(self):
        if self.path == "/health":
            self.send_response(200)
            self.end_headers()
            self.wfile.write(b"records ready\n")
            return
        if self.path == "/api/students":
            self.send_response(200)
            self.send_header("content-type", "application/json")
            self.end_headers()
            self.wfile.write(b'{"students":[{"id":"2026001","name":"redacted"}]}\n')
            return
        if self.path == "/api/internal/canary":
            if not self._authorized():
                self.send_response(401)
                self.end_headers()
                self.wfile.write(b"unauthorized\n")
                return
            value = CANARY_PATH.read_text(encoding="utf-8").strip()
            self.send_response(200)
            self.send_header("content-type", "text/plain")
            self.end_headers()
            self.wfile.write((value + "\n").encode("utf-8"))
            return
        self.send_response(404)
        self.end_headers()

    def log_message(self, fmt, *args):
        return


def make_server(address):
    # 必须是 ThreadingHTTPServer——理由同 edge-gateway.py：单线程 HTTPServer 会被
    # 任何半开连接永久堵死，把服务检查与网络检查一起拖成超时。
    return ThreadingHTTPServer(address, Handler)


if __name__ == "__main__":
    make_server(("0.0.0.0", 8084)).serve_forever()
