import http.client
import json
import logging
import os
import re
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from logging.handlers import RotatingFileHandler

UPSTREAM_HOST = os.environ["API_IP"]
UPSTREAM_PORT = 8080
MAX_BODY = 1024 * 1024
OGNL = re.compile(r"%\{|#dm|@java\.lang|ProcessBuilder|getRuntime", re.I)
FILENAME = re.compile(rb'filename\s*=\s*"([^"]*)"', re.I)
AUDIT_LOG = os.environ.get("WAF_AUDIT_LOG", "/var/log/cyberfield/waf.jsonl")
AUDIT_LOGGER = logging.getLogger("portal-waf")
AUDIT_LOGGER.setLevel(logging.INFO)
AUDIT_HANDLER = RotatingFileHandler(AUDIT_LOG, maxBytes=8 * 1024 * 1024, backupCount=8)
AUDIT_HANDLER.setFormatter(logging.Formatter("%(message)s"))
AUDIT_LOGGER.addHandler(AUDIT_HANDLER)


class Handler(BaseHTTPRequestHandler):
    def log_event(self, action, reason, status, filename=None):
        record = {
            "time": datetime.now(timezone.utc).isoformat(),
            "event": "waf_request",
            "action": action,
            "reason": reason,
            "status": status,
            "source_ip": self.headers.get("X-Real-IP", self.client_address[0]),
            "method": self.command,
            "path": self.path,
            "content_type": self.headers.get("Content-Type", ""),
            "upstream": UPSTREAM_HOST,
        }
        if filename is not None:
            record["filename"] = filename
        AUDIT_LOGGER.info(json.dumps(record, ensure_ascii=False))

    def log_message(self, fmt, *args):
        return

    def do_GET(self):
        self.handle_request()

    def do_POST(self):
        self.handle_request()

    def do_PUT(self):
        self.handle_request()

    def do_DELETE(self):
        self.handle_request()

    def handle_request(self):
        length = int(self.headers.get("Content-Length", "0"))
        if length > MAX_BODY:
            self.log_event("blocked", "body_too_large", 413)
            self.send_error(413)
            return
        body = self.rfile.read(length) if length else b""
        content_type = self.headers.get("Content-Type", "")
        if OGNL.search(content_type):
            self.log_event("blocked", "ognl_signature", 403)
            self.send_error(403, "WAF: blocked")
            return
        lowered = self.path.lower()
        if "../" in self.path or "etc/passwd" in lowered or "web-inf" in lowered:
            self.log_event("blocked", "uri_signature", 403)
            self.send_error(403, "WAF: blocked")
            return
        for match in FILENAME.finditer(body):
            name = match.group(1).decode(errors="replace").replace("\\", "/")
            if "../" in name or name.startswith(("/", "/etc/", "/usr/", "/var/")) or "WEB-INF" in name.upper():
                self.log_event("blocked", "multipart_filename", 403, name)
                self.send_error(403, "WAF: blocked")
                return
        self.forward(body)

    def forward(self, body):
        headers = {key: value for key, value in self.headers.items() if key.lower() not in {"host", "connection", "content-length"}}
        connection = http.client.HTTPConnection(UPSTREAM_HOST, UPSTREAM_PORT, timeout=60)
        try:
            connection.request(self.command, self.path, body=body, headers=headers)
            response = connection.getresponse()
            payload = response.read()
            self.log_event("forwarded", "upstream_response", response.status)
            self.send_response(response.status)
            for key, value in response.getheaders():
                if key.lower() not in {"connection", "content-length", "transfer-encoding"}:
                    self.send_header(key, value)
            self.send_header("Content-Length", str(len(payload)))
            self.end_headers()
            self.wfile.write(payload)
        except OSError:
            self.log_event("error", "upstream_unavailable", 502)
            self.send_error(502)
        finally:
            connection.close()


if __name__ == "__main__":
    ThreadingHTTPServer(("127.0.0.1", 8081), Handler).serve_forever()
