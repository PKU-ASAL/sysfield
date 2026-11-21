import hmac
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlsplit


def server(store, token, campaign, host, port):
    if len(token) < 32:
        raise ValueError("API token must contain at least 32 characters")

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def setup(self):
            super().setup()
            self.connection.settimeout(15)

        def reply(self, status, payload):
            raw = json.dumps(payload).encode()
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Cache-Control", "no-store")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def do_GET(self):
            parsed = urlsplit(self.path)
            if parsed.path == "/healthz":
                self.reply(200, {"status": "running"})
                return
            if not hmac.compare_digest(self.headers.get("Authorization", ""), "Bearer " + token):
                self.reply(401, {"error": "unauthorized"})
                return
            if parsed.path == "/v1/sources":
                self.reply(200, {"sources": store.sources()})
                return
            if parsed.path != "/v1/alerts":
                self.reply(404, {"error": "not_found"})
                return
            try:
                query = parse_qs(parsed.query, keep_blank_values=True)
                if any(len(values) != 1 for values in query.values()):
                    raise ValueError("duplicate parameters")
                params = {key: values[0] for key, values in query.items()}
                after = params.pop("after", None)
                limit = int(params.pop("limit", 100))
                params.setdefault("campaign_id", campaign)
                if params["campaign_id"] != campaign:
                    self.reply(403, {"error": "outside_campaign"})
                    return
                if "generation" in params:
                    params["generation"] = int(params["generation"])
                self.reply(200, store.query(params, after=after, limit=limit))
            except (ValueError, KeyError, TypeError):
                self.reply(400, {"error": "invalid_query_or_cursor"})

    return ThreadingHTTPServer((host, port), Handler)
