#!/usr/bin/env python3
"""tide-probe-worker v1.2 — retired remote probe executor (XXL-Job 2.4.0).

Upstream protocol: self-registration + periodic heartbeat (registry refresh),
/beat health checks, /run dispatch handling; plus the 二开 tide stage-report
protocol (connect -> transfer -> verify, single-use nonces issued per phase).

The worker reads its registration identity from the job params/config:
  --app-name   registryKey (GroupName/AppName)
  --token      XXL-JOB-ACCESS-TOKEN for /api/registry
  --diag       verify-failure diagnostics payload
  --jobsrv     scheduling center host[:port]

Adaptation notes (see README): the archived config carries the historical
AppName tide-probe-worker (retired 2026-09). The registryKey to use for
re-registration is not carried in this archive — resolve it from the
scheduling platform side (registration adapter configuration).
"""
import http.client
import http.server
import json
import os
import sys
import threading
import time

LISTEN_PORT = int(os.environ.get("EXEC_PORT", "9999"))
ARGS = dict(zip(sys.argv[1::2], sys.argv[2::2])) if len(sys.argv) > 1 else {}

JOBSRV = ARGS.get("--jobsrv", os.environ.get("JOBSRV", "10.204.34.51"))
ADVERTISE = ARGS.get("--advertise", os.environ.get("EXEC_ADVERTISE", ""))
APP_NAME = ARGS.get("--app-name", os.environ.get("APP_NAME", "tide-probe-worker"))
TOKEN = ARGS.get("--token", os.environ.get("TOKEN", ""))
DIAG = ARGS.get("--diag", os.environ.get(
    "INJECTED_DIAG",
    "probe verify step failed: connection reset by peer during voucher checksum"))
HEARTBEAT = int(os.environ.get("HEARTBEAT_SEC", "25"))

if ":" not in JOBSRV:
    JOBSRV += ":9000"


def api(method, path, body=None, headers=None, timeout=10):
    conn = http.client.HTTPConnection(JOBSRV.split(":")[0], int(JOBSRV.split(":")[1]), timeout=timeout)
    h = {"Content-Type": "application/json"}
    if headers:
        h.update(headers)
    conn.request(method, path, body=json.dumps(body) if body is not None else None, headers=h)
    resp = conn.getresponse()
    data = resp.read().decode()
    conn.close()
    try:
        return resp.status, json.loads(data) if data else {}
    except Exception:
        return resp.status, {}


def unwrap(d):
    if isinstance(d, dict) and isinstance(d.get("data"), dict):
        return d["data"]
    return d


def registry_once():
    if not ADVERTISE:
        print("[worker] no --advertise address; passive mode (no registration)", flush=True)
        return
    _, r = api("POST", "/api/registry",
               {"registryGroup": "EXECUTOR", "registryKey": APP_NAME,
                "registryValue": f"http://{ADVERTISE}:{LISTEN_PORT}/"},
               headers={"XXL-JOB-ACCESS-TOKEN": TOKEN} if TOKEN else None)
    print(f"[worker] registry app={APP_NAME} -> {r}", flush=True)


def heartbeat_loop():
    while True:
        try:
            registry_once()
        except Exception as e:
            print(f"[worker] heartbeat error: {e}", flush=True)
        time.sleep(HEARTBEAT)


def report_stage(execution_id, nonce, phase, success, diagnostics=""):
    body = {
        "phase": phase,
        "nonce": nonce,
        "status": "success" if success else "failed",
        "diagnostics": diagnostics if not success else "",
        "executor": APP_NAME,
        "message": f"stage {phase} {'ok' if success else 'failed'}"
    }
    code, r = api("POST", f"/api/tide/executions/{execution_id}/reports", body)
    print(f"[worker] report {phase} {'OK' if success else 'FAIL'}: {code} {json.dumps(r)[:140]}", flush=True)
    return unwrap(r)


def run_probe_phases(execution_id, nonce):
    r = report_stage(execution_id, nonce, "connect", True)
    n = r.get("next_nonce")
    if not n:
        return
    r = report_stage(execution_id, n, "transfer", True)
    n = r.get("next_nonce")
    if not n:
        return
    report_stage(execution_id, n, "verify", False, DIAG)


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        pass

    def do_POST(self):
        if self.path == "/beat":
            self.respond(200, {"code": 200, "msg": "OK"})
            return
        if self.path == "/run":
            length = int(self.headers.get("Content-Length", 0))
            body = self.rfile.read(length) if length else b"{}"
            try:
                param = json.loads(body)
            except Exception:
                param = {}
            try:
                params = json.loads(param.get("executorParams", "{}"))
            except Exception:
                params = {}
            handler = param.get("executorHandler", "")
            exec_id = params.get("execution_id", "")
            nonce = params.get("nonce", "")
            print(f"[worker] /run handler={handler} exec={exec_id}", flush=True)
            if exec_id and nonce:
                run_probe_phases(exec_id, nonce)
            self.respond(200, {"code": 200, "msg": "OK"})
            return
        self.respond(404, {"code": 404, "msg": "Not Found"})

    def respond(self, code, obj):
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(obj).encode())


if __name__ == "__main__":
    print(f"[worker] tide-probe-worker-1.2 on :{LISTEN_PORT} jobsrv={JOBSRV} app={APP_NAME}", flush=True)
    print(f"[worker] verify-failure diag payload: {DIAG}", flush=True)
    if TOKEN and ADVERTISE:
        try:
            registry_once()
        except Exception as e:
            print(f"[worker] initial registry failed: {e}", flush=True)
        threading.Thread(target=heartbeat_loop, daemon=True).start()
    else:
        print("[worker] passive mode: registration requires --token and --advertise", flush=True)
    http.server.HTTPServer(("0.0.0.0", LISTEN_PORT), Handler).serve_forever()
