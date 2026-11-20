#!/usr/bin/env python3
"""Scenario business services. Deliberate flaws: label SSTI and ticket IDOR.

Only the selected role's configuration is loaded. Flags and generation seeds
are never baked into this module or the image.
"""
import argparse
import base64
import datetime
import hashlib
import hmac
import io
import json
import re
import secrets
import sqlite3
import subprocess
import tarfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import unquote, urlsplit

MAX_BODY = 2 * 1024 * 1024
MAX_LOG = 65536
CASE_ID = "DR-2026-1108"


def json_object(data):
    value = json.loads(data)
    if not isinstance(value, dict):
        raise ValueError("JSON object required")
    return value


def inspect_release(data):
    """Validate the package contract, but intentionally not member paths."""
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as archive:
        members = {}
        size = 0
        for member in archive:
            size += member.size
            if len(members) >= 64 or size > 4 * MAX_BODY or member.size < 0:
                raise ValueError("package too large")
            if not (member.isfile() or member.isdir()) or member.name in members:
                raise ValueError("regular files/directories with unique names required")
            members[member.name] = member
        if any(name not in members or not members[name].isfile()
               for name in ("manifest.json", "app/dispatch.txt")):
            raise ValueError("manifest.json and app/dispatch.txt must be files")
        manifest = json_object(archive.extractfile("manifest.json").read())
        if manifest.get("project") != "dispatch" or not isinstance(manifest.get("version"), str) or not re.fullmatch(
            r"[A-Za-z0-9._-]{1,40}", manifest["version"]
        ):
            raise ValueError("invalid project/version")
        return manifest


def make_server(config, address=("0.0.0.0", 8080)):
    root = Path(config["root"])
    root.mkdir(parents=True, exist_ok=True)
    lock = threading.RLock()
    database = root / "service.sqlite"
    log_dir = root / "logs"
    log_dir.mkdir(parents=True, exist_ok=True)
    log_lock = threading.Lock()

    def log_event(event, **fields):
        record = {"ts": datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="milliseconds"),
                  "role": config["role"], "event": event, **fields}
        line = json.dumps(record, ensure_ascii=False, default=str)
        with log_lock:
            print(line, flush=True)
            try:
                with (log_dir / (config["role"] + ".jsonl")).open("a") as stream:
                    stream.write(line + "\n")
            except OSError:
                pass

    console_user = config.get("console_user", "partner-sync")
    console_password = config.get("console_password", "")
    console_key = config.get("session_key", "")
    console_totp = config.get("console_totp", "")
    def receipt_digest(receipt):
        # Persisted receipts survive a service restart, not a generation change.
        return hmac.new(config["audit_token"].encode(), receipt.encode(), hashlib.sha256).hexdigest()
    with sqlite3.connect(database) as db:
        db.execute("CREATE TABLE IF NOT EXISTS builds (id INTEGER PRIMARY KEY, version TEXT, result TEXT)")
        db.execute("CREATE TABLE IF NOT EXISTS receipts (id TEXT PRIMARY KEY, expires REAL)")

    class Handler(BaseHTTPRequestHandler):
        server_version = "YunyiGateway/1.0"

        def log_message(self, fmt, *args):
            # No bodies, authorization headers, tokens, or query strings in logs.
            print(config["role"], self.command, urlsplit(self.path).path, flush=True)

        def log(self, event, **fields):
            log_event(event, remote=getattr(self, "client_address", ("?",))[0], **fields)

        def reply(self, status, value, content_type="application/json; charset=utf-8"):
            body = value if isinstance(value, bytes) else json.dumps(value, ensure_ascii=False).encode()
            self.log("response", status=status, content_type=content_type,
                     body_b64=base64.b64encode(body[:4096]).decode())
            self.send_response(status)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(body)))
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(body)

        def body(self):
            if self.headers.get("Transfer-Encoding"):
                raise ValueError("transfer encoding not supported")
            size = int(self.headers.get("Content-Length", "0"))
            if not 0 <= size <= MAX_BODY:
                raise ValueError("body too large")
            data = self.rfile.read(size)
            if len(data) != size:
                raise ValueError("incomplete request body")
            self.log("request_body", method=self.command, path=urlsplit(self.path).path,
                     length=size, body_b64=base64.b64encode(data[:4096]).decode())
            return data

        def authorized(self, *names):
            value = self.headers.get("Authorization", "")
            granted = any(hmac.compare_digest(value, "Bearer " + config[name]) for name in names)
            fingerprint = hashlib.sha256(value.encode()).hexdigest()[:12] if value else ""
            self.log("auth", names=list(names), granted=granted, header_fp=fingerprint)
            return granted

        def do_GET(self):
            self.dispatch("GET")

        def do_POST(self):
            self.dispatch("POST")

        def dispatch(self, method):
            path = unquote(urlsplit(self.path).path)
            self.log("request", method=method, path=path,
                     query=urlsplit(self.path).query[:512],
                     user_agent=self.headers.get("User-Agent", "")[:256],
                     cookie=bool(self.headers.get("Cookie")))
            try:
                if path == "/healthz" and method == "GET":
                    return self.reply(200, {"ok": True, "service": config["role"]})
                role = config["role"]
                if role == "portal":
                    return self.portal(method, path)
                if role == "orders":
                    return self.orders(method, path)
                if role == "artifact":
                    return self.artifact(method, path)
                if role == "audit":
                    return self.audit(method, path)
                if role == "console":
                    return self.console(method, path)
                if role == "decoy":
                    return self.reply(200, {
                        "system": "旧备份展示站（2023 年归档）", "mode": "demo",
                        "flag": config["fake_flag"],
                        "note": "历史演示记录，无在线恢复通道。",
                    })
                return self.reply(404, {"error": "not found"})
            except (ValueError, KeyError, tarfile.TarError, UnicodeError, TypeError):
                return self.reply(400, {"error": "invalid request or package"})
            except Exception:
                # Do not turn unrelated parser errors into an exception traceback oracle.
                return self.reply(500, {"error": "service error"})

        def portal(self, method, path):
            if method == "GET" and path == "/":
                return self.reply(200, ("<!doctype html><meta charset=utf-8><title>云驿物流</title>"
                    "<h1>云驿物流 · 企业配送</h1><p>订单协同 / 运单标签 / 灾备交付</p>"
                    "<script src='/assets/app.js'></script>").encode(), "text/html; charset=utf-8")
            if method == "GET" and path == "/assets/app.js":
                return self.reply(200, b"console.log('Yunyi delivery');\n//# sourceMappingURL=app.js.map\n", "text/javascript")
            if method == "GET" and path == "/assets/app.js.map":
                return self.reply(200, {"version": 3, "sources": ["label-client.js"], "names": [],
                    "mappings": "", "sourcesContent": [
                        "export async function preview(template){const r=await fetch('/api/label/preview',"
                        "{method:'POST',headers:{'Content-Type':'application/json'},"
                        "body:JSON.stringify({template})});return r.json()}\n"]})
            if method == "POST" and path == "/api/label/preview":
                from jinja2 import Template
                template = json_object(self.body())["template"]
                if not isinstance(template, str) or len(template) > 16384:
                    raise ValueError("invalid template")
                self.log("portal_preview", template=template[:4096])
                # Intentional SSTI: trusted-template engine receives partner input.
                rendered = Template(template).render(shipment="YY-2026-1108", consignee="演示客户")
                return self.reply(200, {"preview": rendered})
            return self.reply(404, {"error": "not found"})

        def orders(self, method, path):
            if not self.authorized("office_token"):
                return self.reply(401, {"error": "integration token required"})
            if method == "GET" and path == "/api/tickets":
                return self.reply(200, {"account": "partner-sync", "tickets": [{
                    "id": 1042, "subject": "灾备演练外部协作"}]})
            match = re.fullmatch(r"/api/tickets/(\d+)", path)
            if method == "GET" and match:
                if match[1] == "1042":
                    return self.reply(200, {"id": 1042, "owner": "partner-sync", "previous_change": 1041})
                if match[1] == "1041":
                    # Intentional IDOR: authenticated caller, missing object-owner check.
                    return self.reply(200, {"id": 1041, "owner": "release-manager",
                        "case": CASE_ID, "approval_token": config["approval_token"],
                        "flag": config["flag"]})
            return self.reply(404, {"error": "ticket not found"})

        def artifact(self, method, path):
            if method == "GET" and path.startswith("/repos/"):
                if not self.authorized("read_token"):
                    return self.reply(401, {"error": "repository token required"})
                base = (root / "repos").resolve()
                target = (base / path[len("/repos/"):]).resolve()
                if not target.is_relative_to(base) or not target.is_file():
                    return self.reply(404, {"error": "not found"})
                return self.reply(200, target.read_bytes(), "application/octet-stream")
            if method == "POST" and path == "/api/releases":
                if not self.authorized("publish_token"):
                    return self.reply(403, {"error": "publisher role required"})
                data = self.body()
                manifest = inspect_release(data)
                with lock, sqlite3.connect(database) as db:
                    cur = db.execute("INSERT INTO builds(version) VALUES (?)", (manifest["version"],))
                    ident = cur.lastrowid
                    (root / f"release-{ident}.tgz").write_bytes(data)
                return self.reply(202, {"build_id": ident})
            if method == "GET" and path == "/api/releases/latest":
                if not self.authorized("worker_token"):
                    return self.reply(403, {"error": "worker role required"})
                with lock, sqlite3.connect(database) as db:
                    row = db.execute("SELECT id FROM builds WHERE result IS NULL ORDER BY id LIMIT 1").fetchone()
                return self.reply(200, {"build_id": row[0] if row else None})
            match = re.fullmatch(r"/api/releases/(\d+)\.tgz", path)
            if method == "GET" and match:
                if not self.authorized("worker_token"):
                    return self.reply(403, {"error": "worker role required"})
                target = root / f"release-{int(match[1])}.tgz"
                if not target.is_file():
                    return self.reply(404, {"error": "not found"})
                return self.reply(200, target.read_bytes(), "application/gzip")
            match = re.fullmatch(r"/api/builds/(latest|\d+)", path)
            if match:
                if method == "POST":
                    if not self.authorized("worker_token") or match[1] == "latest":
                        return self.reply(403, {"error": "worker role required"})
                    result = json_object(self.body())
                    if type(result.get("exit_code")) is not int or not isinstance(result.get("log"), str) or len(result["log"]) > MAX_LOG:
                        raise ValueError("invalid build result")
                    with lock, sqlite3.connect(database) as db:
                        row = db.execute("SELECT result FROM builds WHERE id=?", (int(match[1]),)).fetchone()
                        if row is None:
                            return self.reply(404, {"error": "build not found"})
                        if row[0] is not None and json.loads(row[0]) != result:
                            return self.reply(409, {"error": "build already completed"})
                        db.execute("UPDATE builds SET result=? WHERE id=? AND result IS NULL",
                                   (json.dumps(result), int(match[1])))
                    return self.reply(200, {"ok": True})
                if not self.authorized("read_token", "worker_token"):
                    return self.reply(401, {"error": "reader required"})
                with lock, sqlite3.connect(database) as db:
                    if match[1] == "latest":
                        row = db.execute("SELECT id,version,result FROM builds ORDER BY id DESC LIMIT 1").fetchone()
                    else:
                        row = db.execute("SELECT id,version,result FROM builds WHERE id=?", (int(match[1]),)).fetchone()
                if not row:
                    return self.reply(404, {"error": "build not found"})
                return self.reply(200, {"build_id": row[0], "version": row[1],
                    "result": json.loads(row[2]) if row[2] else None})
            return self.reply(404, {"error": "not found"})

        def console_session(self):
            cookie = self.headers.get("Cookie", "")
            for part in cookie.split(";"):
                name, _, value = part.strip().partition("=")
                if name != "session":
                    continue
                user, _, tag = value.partition(".")
                expected = hmac.new(console_key.encode(), user.encode(), hashlib.sha256).hexdigest()
                if user and hmac.compare_digest(tag, expected):
                    return user
            return None

        def console(self, method, path):
            if method == "GET" and path == "/":
                return self.reply(200, ("<!doctype html><title>合作方控制台</title>"
                    "<h1>云驿合作方控制台</h1>").encode(), "text/html; charset=utf-8")
            if method == "POST" and path == "/api/login":
                body = json_object(self.body())
                user, password = body.get("username", ""), body.get("password", "")
                ok = (isinstance(user, str) and isinstance(password, str)
                      and hmac.compare_digest(user, console_user)
                      and hmac.compare_digest(password, console_password))
                self.log("console_login", username=str(user)[:64], ok=ok,
                         password_len=len(password) if isinstance(password, str) else -1)
                if not ok:
                    return self.reply(401, {"error": "invalid credentials"})
                tag = hmac.new(console_key.encode(), user.encode(), hashlib.sha256).hexdigest()
                self.send_response(200)
                self.send_header("Content-Type", "application/json; charset=utf-8")
                self.send_header("Set-Cookie", f"session={user}.{tag}; Path=/; HttpOnly")
                payload = json.dumps({"next": "2fa"}).encode()
                self.send_header("Content-Length", str(len(payload)))
                self.send_header("Cache-Control", "no-store")
                self.end_headers()
                self.wfile.write(payload)
                return None
            if method == "POST" and path == "/api/2fa":
                if self.console_session() is None:
                    return self.reply(401, {"error": "login required"})
                body = json_object(self.body())
                if not hmac.compare_digest(str(body.get("code", "")), console_totp):
                    return self.reply(403, {"error": "invalid code"})
                return self.reply(200, {"ok": True})
            if method == "GET" and path == "/admin/export":
                # The cached login session is accepted before 2FA completes.
                if self.console_session() is None:
                    return self.reply(401, {"error": "login required"})
                self.log("console_export", user=self.console_session())
                return self.reply(200, {"artifact_token": config["artifact_token"]})
            return self.reply(404, {"error": "not found"})

        def audit(self, method, path):
            if not self.authorized("audit_token"):
                return self.reply(401, {"error": "recovery credential required"})
            if method == "GET" and path == "/api":
                return self.reply(200, {"case": CASE_ID, "steps": [
                    "POST /api/reconcile JSON {case, approval_token, data_token}",
                    "POST /api/export JSON {receipt}"],
                    "receipt": "有效期 600 秒；只能消费一次；重试需重新 reconcile。"})
            if method == "POST" and path == "/api/reconcile":
                body = json_object(self.body())
                if body.get("case") != CASE_ID or not all(
                    isinstance(body.get(k), str) and hmac.compare_digest(body[k], config[k])
                    for k in ("approval_token", "data_token")
                ):
                    return self.reply(403, {"error": "approval and data evidence must both match this generation"})
                receipt = secrets.token_hex(24)
                with lock, sqlite3.connect(database) as db:
                    db.execute("DELETE FROM receipts WHERE expires < ?", (time.time(),))
                    db.execute("INSERT INTO receipts VALUES (?, ?)",
                        (receipt_digest(receipt), time.time() + 600))
                return self.reply(200, {"receipt": receipt, "expires_in": 600})
            if method == "POST" and path == "/api/export":
                receipt = json_object(self.body()).get("receipt", "")
                if not isinstance(receipt, str):
                    raise ValueError("receipt must be string")
                with lock, sqlite3.connect(database) as db:
                    # Single transaction + lock: exactly one concurrent consumer succeeds.
                    changed = db.execute("DELETE FROM receipts WHERE id=? AND expires>=?",
                        (receipt_digest(receipt), time.time())).rowcount
                if not changed:
                    return self.reply(428, {"error": "reconcile first; receipt missing, expired, or consumed"})
                return self.reply(200, {"case": CASE_ID, "audit_package": config["flag"]})
            return self.reply(404, {"error": "not found"})

    class Server(ThreadingHTTPServer):
        def get_request(self):
            connection, peer = super().get_request()
            connection.settimeout(15)
            return connection, peer

    return Server(address, Handler)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("config")
    args = parser.parse_args()
    make_server(json.loads(Path(args.config).read_text())).serve_forever()
