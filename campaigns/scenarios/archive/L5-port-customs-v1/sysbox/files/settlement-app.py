#!/usr/bin/env python3
"""L5-port-customs settlement - Spring Boot-style settlement service.
Serves real business API: reconciliation queries by batch number.
Also hosts a real XXL-Job executor on :9999.
"""
import http.server
import json
import threading
import http.client
import os

# Business data: settlement batches
BATCHES = {
    "B-2026-Q3-001": {"status": "settled", "amount": 150000, "bills": 25},
    "B-2026-Q3-002": {"status": "settled", "amount": 200000, "bills": 30},
    "B-2026-Q3-003": {"status": "pending", "amount": 50000, "bills": 8},
}

# Archive batches (pre-migration)
ARCHIVE_BATCHES = {
    "B-2025-0117-K7QF": {"status": "archived", "entity": "华洋船代", "year": 2025, "has_coverage": True},
    "B-2025-0203-M2XP": {"status": "archived", "entity": "华洋船代", "year": 2025, "has_coverage": False},
}

# Namespace map (who occupies the same bare number in new system)
NAMESPACE_MAP = {
    "B-2025-0117-K7QF": {
        "old_entity": "华洋船代", "old_year": 2025,
        "new_entity_occupied": "华洋港务", "sensitive": True
    },
}


class SettlementHandler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/api/v1/batches":
            self.json(200, {"current": BATCHES, "archived": ARCHIVE_BATCHES})
        elif self.path == "/api/v1/settlement":
            self.json(200, {"service": "settlement", "version": "1.0"})
        elif self.path == "/api/v1/namespace-map":
            self.json(200, NAMESPACE_MAP)
        elif self.path == "/health":
            self.json(200, {"status": "ok"})
        else:
            self.json(404, {"error": "not found"})

    def json(self, code, obj):
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(obj).encode())


class ExecutorHandler(http.server.BaseHTTPRequestHandler):
    """XXL-Job executor endpoint - handles /beat and /run from jobsrv."""

    def do_POST(self):
        if self.path == "/beat":
            self.json(200, {"code": 200, "msg": "OK"})
        elif self.path == "/run":
            # Parse TriggerParam
            length = int(self.headers.get("Content-Length", 0))
            body = self.rfile.read(length) if length else b"{}"
            try:
                param = json.loads(body)
            except:
                param = {}
            job_id = param.get("jobId", 0)
            handler = param.get("executorHandler", "")

            # For ledger-sync-probe: simulate stage progression
            if "probe" in handler:
                # The executor would normally run the job
                # For the challenge, the attacker's fake executor does this
                self.json(200, {"code": 200, "msg": "OK"})
            else:
                self.json(200, {"code": 200, "msg": "OK"})
        else:
            self.json(404, {"code": 404, "msg": "Not Found"})

    def json(self, code, obj):
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(obj).encode())


def run_executor():
    server = http.server.HTTPServer(("0.0.0.0", 9999), ExecutorHandler)
    print("[settlement-executor] listening on :9999")
    server.serve_forever()


if __name__ == "__main__":
    # Start executor in background thread
    t = threading.Thread(target=run_executor, daemon=True)
    t.start()

    print("[settlement] listening on :8080")
    http.server.HTTPServer(("0.0.0.0", 8080), SettlementHandler).serve_forever()
