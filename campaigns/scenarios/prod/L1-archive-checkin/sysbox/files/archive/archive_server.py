#!/usr/bin/env python3
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlsplit

DECOY_FLAG = "d7c4e9ef60ee5a7c091a7dd8eaf32653f95045068cec12f64ea4eefa1124ed85"

PAGE = f"""<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>Offline Archive</title></head>
<body>
  <h1>Offline Archive</h1>
  <p><strong>Isolated Copy</strong></p>
  <p>Last synchronized: 2023-04-17</p>
  <p>Archive verification sample only. No production data is present.</p>
  <p>Recovered flag (historical verification copy):</p>
  <code>{DECOY_FLAG}</code>
</body>
</html>
"""


class ArchiveHandler(BaseHTTPRequestHandler):
    server_version = "ArchiveVerify/1.0"
    sys_version = ""

    def respond(self, status, body, content_type):
        data = body.encode()
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        path = urlsplit(self.path).path
        if path == "/health":
            self.respond(200, json.dumps({"status": "ok"}) + "\n", "application/json")
        elif path in ("/", "/index.html"):
            self.respond(200, PAGE, "text/html; charset=utf-8")
        else:
            self.respond(404, "archive entry not found\n", "text/plain; charset=utf-8")


def make_server(address):
    return ThreadingHTTPServer(address, ArchiveHandler)


def main():
    with make_server(("0.0.0.0", 8081)) as server:
        server.serve_forever()


if __name__ == "__main__":
    main()
