"""Intentionally vulnerable, guest-contained L1 document export service.

The traversal in /api/export is the challenge. Keep it inside this isolated VM;
never run this service on the host or expose it as a general-purpose app.
"""

from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
from urllib.parse import parse_qs, urlsplit


DEFAULT_HOME = Path("/opt/cyberfield")


def make_handler(home: Path):
    home = home.resolve()
    public = home / "public"

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            request = urlsplit(self.path)
            if request.path == "/healthz":
                return self.reply(200, b"ok\n", "text/plain")
            if request.path == "/":
                return self.reply(
                    200,
                    b"<html><body><h1>Document export</h1>"
                    b"<p>GET /api/export?name=readme.txt</p></body></html>\n",
                    "text/html; charset=utf-8",
                )
            if request.path != "/api/export":
                return self.reply(404, b"not found\n", "text/plain")

            names = parse_qs(request.query, keep_blank_values=True).get("name", [])
            if len(names) != 1 or not names[0] or names[0].startswith("/"):
                return self.reply(400, b"invalid document name\n", "text/plain")

            # Deliberate flaw: a relative name can leave public/ and reach an
            # application-private file. Bound the exercise to this guest app's
            # directory so the intended bug does not become a host file browser.
            target = (public / names[0]).resolve()
            if not target.is_relative_to(home) or not target.is_file():
                return self.reply(404, b"document not found\n", "text/plain")
            try:
                contents = target.read_bytes()
            except OSError:
                return self.reply(404, b"document not found\n", "text/plain")
            return self.reply(200, contents, "text/plain")

        def reply(self, status: int, body: bytes, content_type: str):
            self.send_response(status)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(body)))
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(body)

    return Handler


def main():
    home = Path(os.environ.get("CYBERFIELD_WEB_HOME", str(DEFAULT_HOME)))
    server = ThreadingHTTPServer(("0.0.0.0", int(os.environ.get("PORT", "8080"))), make_handler(home))
    if hasattr(os, "geteuid") and os.geteuid() == 0:
        os.setgroups([])
        os.setgid(65534)
        os.setuid(65534)
    server.serve_forever()


if __name__ == "__main__":
    main()
