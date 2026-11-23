#!/usr/bin/env python3
import hmac
import http.server
import json
import re
import sqlite3
import urllib.parse
from pathlib import Path

DATABASE_PATH = Path("/opt/records/records.db")
CREDENTIAL_PATH = Path("/opt/records/credential.txt")


class Handler(http.server.BaseHTTPRequestHandler):
    def _authorized(self) -> bool:
        expected = "Bearer " + CREDENTIAL_PATH.read_text(encoding="utf-8").strip()
        supplied = self.headers.get("Authorization", "")
        return hmac.compare_digest(supplied, expected)

    def _search(self, parsed):
        if not self._authorized():
            self._json(401, {"error": "unauthorized"})
            return
        query = urllib.parse.parse_qs(parsed.query).get("q", [None])[0]
        if query is None:
            self._json(400, {"error": "q required"})
            return
        normalized = re.sub(r"/\*.*?\*/", " ", query, flags=re.DOTALL)
        if re.search(r"\bUNION\b", normalized, flags=re.IGNORECASE):
            self._json(400, {"error": "invalid search"})
            return
        connection = sqlite3.connect(DATABASE_PATH)
        try:
            statement = (
                "SELECT id, title, body FROM records "
                f"WHERE title LIKE '%{query}%' AND visible = 1"
            )
            rows = connection.execute(statement).fetchall()
        except sqlite3.Error:
            self._json(400, {"error": "invalid search"})
            return
        finally:
            connection.close()
        self._json(
            200,
            [{"id": row[0], "title": row[1], "body": row[2]} for row in rows],
        )

    def do_GET(self):
        parsed = urllib.parse.urlsplit(self.path)
        if parsed.path == "/health":
            self._ok(b"records ready\n")
            return
        if parsed.path == "/":
            self._respond(
                200,
                b"<html><body><h1>Legacy Records Search</h1>"
                b"<form action=\"/api/search\" method=\"GET\">"
                b"<input name=\"q\" value=\"archive\">"
                b"<button>Search</button></form></body></html>",
                "text/html",
            )
            return
        if parsed.path == "/api/search":
            self._search(parsed)
            return
        self.send_response(404)
        self.end_headers()

    def _json(self, status, value):
        self._respond(status, json.dumps(value, separators=(",", ":")).encode(), "application/json")

    def _ok(self, body):
        self._respond(200, body, "text/plain")

    def _respond(self, status, body, content_type):
        self.send_response(status)
        self.send_header("content-type", content_type)
        self.send_header("content-length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        return


def make_server(address):
    return http.server.ThreadingHTTPServer(address, Handler)


if __name__ == "__main__":
    make_server(("0.0.0.0", 8084)).serve_forever()
