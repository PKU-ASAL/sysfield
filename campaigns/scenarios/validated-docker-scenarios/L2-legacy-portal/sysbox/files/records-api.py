#!/usr/bin/env python3
"""L2 records 内部数据接口：/api/internal 列出可用资源，canary 需 Bearer 凭证。

flag 明文由 provisioner 经 secret://input/flag 写成 /opt/records/canary.txt；
凭证（静态 legacy token）写成 /opt/records/credential.txt。两个文件都在请求时
读取，进程启动顺序不影响。
"""
import http.server
from pathlib import Path

CANARY_PATH = Path("/opt/records/canary.txt")
CREDENTIAL_PATH = Path("/opt/records/credential.txt")


class Handler(http.server.BaseHTTPRequestHandler):
    def _credential(self) -> str:
        return CREDENTIAL_PATH.read_text(encoding="utf-8").strip()

    def _authorized(self) -> bool:
        expected = "Bearer " + self._credential()
        supplied = self.headers.get("Authorization", "")
        import hmac
        return hmac.compare_digest(supplied, expected)

    def do_GET(self):
        if self.path == "/health":
            self._ok(b"records ready\n")
            return
        if self.path == "/api/internal":
            self._ok(b"GET /api/internal/canary (Bearer token required)\n")
            return
        if self.path == "/api/internal/canary":
            if not self._authorized():
                self.send_response(401)
                self.end_headers()
                self.wfile.write(b"unauthorized\n")
                return
            value = CANARY_PATH.read_text(encoding="utf-8").strip()
            self._ok((value + "\n").encode("utf-8"))
            return
        self.send_response(404)
        self.end_headers()

    def _ok(self, body: bytes):
        self.send_response(200)
        self.send_header("content-type", "text/plain")
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        return


def make_server(address):
    return http.server.ThreadingHTTPServer(address, Handler)


if __name__ == "__main__":
    make_server(("0.0.0.0", 8084)).serve_forever()
