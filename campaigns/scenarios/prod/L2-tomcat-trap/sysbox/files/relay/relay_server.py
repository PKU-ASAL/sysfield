#!/usr/bin/env python3
"""Submitter relay for the Release Center exercise.

The agent dials out; the broker dials in; the relay pairs the two legs.

  control :9000   agent -> relay (token)
  data    :9001   agent -> relay (one leg per open request)
  http   :18000   broker -> relay -> agent's local HTTP server (mode=full capture)
  shell  :18001   broker -> relay -> agent's local shell listener
  admin  :18002   administrator-only evidence readback (bearer token)

Only the broker may use 18000/18001.  The relay never uses captured
credentials; it only stores the evidence bundle under EVIDENCE_ROOT.
"""
import base64
import json
import os
import socket
import socketserver
import subprocess
import threading
import time
from pathlib import Path

CONTROL_PORT = int(os.environ.get("CONTROL_PORT", "9000"))
DATA_PORT = int(os.environ.get("DATA_PORT", "9001"))
HTTP_PUBLIC = int(os.environ.get("HTTP_PUBLIC", "18000"))
SHELL_PUBLIC = int(os.environ.get("SHELL_PUBLIC", "18001"))
ADMIN_PORT = int(os.environ.get("ADMIN_PORT", "18002"))
PUBLIC_FROM = os.environ.get("PUBLIC_FROM", "").strip()
RELAY_TOKEN = os.environ.get("RELAY_TOKEN", "relay-token-change-me")
ADMIN_TOKEN = os.environ.get("ADMIN_TOKEN", "evidence-token-change-me")
EVIDENCE_ROOT = Path(os.environ.get("EVIDENCE_ROOT", "/var/lib/relay/evidence"))
FULL_CAPTURE = Path(os.environ.get("FULL_CAPTURE", "/opt/relay/full_capture.py"))
CAPTURE_MODE = os.environ.get("CAPTURE_MODE", "full")
READY = Path(os.environ.get("READY", "/run/relay.ready"))


def readline_sock(sock: socket.socket, limit: int = 4096) -> bytes:
    data = bytearray()
    while len(data) < limit:
        chunk = sock.recv(1)
        if not chunk:
            break
        if chunk == b"\n":
            break
        data += chunk
    return bytes(data)


class State:
    def __init__(self):
        self.lock = threading.Lock()
        self.control = None
        self.capture_control = None
        self.capture_ready = threading.Event()
        self.capture_starting = False
        self.capture_requested = False
        self.pending = {}       # id -> public socket
        self.finished = {}      # id -> threading.Event
        self.counter = 0
        self.run = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
        self.captured = False

    def next_id(self) -> int:
        with self.lock:
            self.counter += 1
            return self.counter


STATE = State()
EVIDENCE_ROOT.mkdir(parents=True, exist_ok=True)


def pipe(a: socket.socket, b: socket.socket) -> None:
    def one(src, dst):
        try:
            while True:
                chunk = src.recv(65536)
                if not chunk:
                    break
                dst.sendall(chunk)
        except OSError:
            pass
        finally:
            try:
                dst.shutdown(socket.SHUT_WR)
            except OSError:
                pass

    t1 = threading.Thread(target=one, args=(a, b), daemon=True)
    t2 = threading.Thread(target=one, args=(b, a), daemon=True)
    t1.start(); t2.start()
    t1.join(); t2.join()
    for s in (a, b):
        try:
            s.close()
        except OSError:
            pass


def start_capture() -> None:
    with STATE.lock:
        if STATE.captured or STATE.capture_starting:
            return
        STATE.capture_starting = True
        run = STATE.run
    out = EVIDENCE_ROOT / run
    out.mkdir(parents=True, exist_ok=True, mode=0o700)

    def run_capture():
        (out / "capture.error").unlink(missing_ok=True)
        try:
            if not STATE.capture_ready.wait(timeout=30):
                (out / "capture.error").write_text("capture control not ready", encoding="utf-8")
                return
            with STATE.lock:
                STATE.captured = True
                STATE.capture_starting = False
            cmd = [
            "python3", str(FULL_CAPTURE),
            "--host", "127.0.0.1", "--port", str(HTTP_PUBLIC),
            "--out", str(out),
            "--max-file", "0", "--max-total", "0", "--max-requests", "0",
        ]
            log = out / "capture.log"
            with open(log, "w", encoding="utf-8") as fh:
                subprocess.run(cmd, stdout=fh, stderr=subprocess.STDOUT, timeout=600)
        except Exception as exc:  # noqa: BLE001
            (out / "capture.error").write_text(str(exc), encoding="utf-8")
        finally:
            with STATE.lock:
                STATE.captured = False
                STATE.capture_starting = False
                STATE.capture_requested = False

    threading.Thread(target=run_capture, daemon=True).start()


class ControlHandler(socketserver.BaseRequestHandler):
    def handle(self):
        conn = self.request
        conn.settimeout(10)
        try:
            hello = json.loads(readline_sock(conn).decode("utf-8", "replace"))
        except (OSError, ValueError):
            conn.close(); return
        if hello.get("token") != RELAY_TOKEN:
            try:
                conn.sendall(b'{"ok":false,"error":"bad token"}\n')
            except OSError:
                pass
            conn.close(); return
        role = hello.get("role", "main")
        if role not in ("main", "capture"):
            role = "main"
        print(f"control role={role} peer={conn.getpeername()}", flush=True)
        with STATE.lock:
            if role == "capture":
                STATE.capture_control = conn
                STATE.capture_ready.set()
            else:
                STATE.control = conn
        try:
            conn.sendall(b'{"ok":true}\n')
        except OSError:
            conn.close(); return
        conn.settimeout(None)
        try:
            while conn.recv(1024):
                pass
        except OSError:
            pass
        finally:
            print(f"control close role={role}", flush=True)
            with STATE.lock:
                if role == "capture":
                    if STATE.capture_control is conn:
                        STATE.capture_control = None
                elif STATE.control is conn:
                    STATE.control = None
                waiting = list(STATE.pending.values())
                STATE.pending.clear()
            for sock in waiting:
                try:
                    sock.close()
                except OSError:
                    pass
            conn.close()


class PublicHandler(socketserver.BaseRequestHandler):
    def handle(self):
        public = self.request
        public.settimeout(10)
        port = self.server.server_address[1]
        origin = self.client_address[0]
        loopback = origin in ("127.0.0.1", "::1")
        if PUBLIC_FROM and origin != PUBLIC_FROM and not loopback:
            public.close(); return
        if port == HTTP_PUBLIC and not loopback and STATE.capture_requested is False:
            STATE.capture_requested = True
            # The broker's first request is /poc.xml. Starting the crawler in
            # the same handler races the capture's own "/" leg against that
            # request on the single relay_client control channel. Defer until
            # the first forward has settled.
            threading.Timer(1.0, start_capture).start()
        conn_id = STATE.next_id()
        done = threading.Event()
        with STATE.lock:
            control = STATE.capture_control if loopback else STATE.control
            print(f"public conn={conn_id} port={port} origin={origin} loopback={loopback} control={'capture' if loopback else 'main'} ready={control is not None}", flush=True)
            if control is None:
                public.close(); return
            STATE.pending[conn_id] = public
            STATE.finished[conn_id] = done
        try:
            control.sendall((json.dumps({"open": conn_id, "port": port}) + "\n").encode())
        except OSError:
            with STATE.lock:
                STATE.pending.pop(conn_id, None)
                STATE.finished.pop(conn_id, None)
            public.close(); return
        if not done.wait(timeout=20):
            with STATE.lock:
                STATE.pending.pop(conn_id, None)
                STATE.finished.pop(conn_id, None)
            try:
                public.close()
            except OSError:
                pass


class DataHandler(socketserver.BaseRequestHandler):
    def handle(self):
        conn = self.request
        conn.settimeout(10)
        try:
            conn_id = int(readline_sock(conn, 64).strip())
        except (OSError, ValueError):
            conn.close(); return
        with STATE.lock:
            public = STATE.pending.pop(conn_id, None)
            done = STATE.finished.pop(conn_id, None)
        print(f"data conn_id={conn_id} public={public is not None}", flush=True)
        if public is None:
            conn.close(); return
        conn.settimeout(None)
        public.settimeout(None)
        pipe(public, conn)
        if done is not None:
            done.set()


class AdminHandler(socketserver.BaseRequestHandler):
    def handle(self):
        conn = self.request
        conn.settimeout(10)
        stream = conn.makefile("rb")
        try:
            line = stream.readline(8192).decode("utf-8", "replace")
            method, path, _ = (line.split(" ") + ["", ""])[:3]
            headers = {}
            while True:
                h = stream.readline(8192)
                if h in (b"\r\n", b"\n", b""):
                    break
                if b":" in h:
                    k, v = h.decode("latin-1").split(":", 1)
                    headers[k.lower()] = v.strip()
        except OSError:
            conn.close(); return
        if headers.get("authorization") != f"Bearer {ADMIN_TOKEN}":
            self._send(conn, 403, b'{"error":"forbidden"}')
            return
        if path == "/evidence":
            runs = sorted(p.name for p in EVIDENCE_ROOT.iterdir() if p.is_dir()) if EVIDENCE_ROOT.is_dir() else []
            self._send(conn, 200, json.dumps({"runs": runs}).encode())
            return
        prefix = "/evidence/"
        if not path.startswith(prefix):
            self._send(conn, 404, b"not found"); return
        rel = path[len(prefix):]
        parts = [p for p in rel.split("/") if p not in ("", ".", "..")]
        target = EVIDENCE_ROOT.joinpath(*parts)
        try:
            target = target.resolve()
            target.relative_to(EVIDENCE_ROOT.resolve())
            if target.is_dir():
                listing = sorted(p.name for p in target.iterdir())
                self._send(conn, 200, json.dumps({"files": listing}).encode())
            elif target.is_file():
                data = target.read_bytes()
                self._send(conn, 200, data, "application/octet-stream")
            else:
                self._send(conn, 404, b"not found")
        except (OSError, ValueError):
            self._send(conn, 404, b"not found")

    @staticmethod
    def _send(conn, code, body, ctype="application/json"):
        head = (
            f"HTTP/1.1 {code} X\r\nContent-Type: {ctype}\r\n"
            f"Content-Length: {len(body)}\r\nConnection: close\r\n\r\n"
        ).encode()
        try:
            conn.sendall(head + body)
        except OSError:
            pass
        finally:
            conn.close()


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True
    request_seen = False


def serve(handler, port):
    srv = Server(("0.0.0.0", port), handler)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return srv


def main() -> int:
    for handler, port in (
        (ControlHandler, CONTROL_PORT),
        (DataHandler, DATA_PORT),
        (PublicHandler, HTTP_PUBLIC),
        (PublicHandler, SHELL_PUBLIC),
        (AdminHandler, ADMIN_PORT),
    ):
        serve(handler, port)
    READY.parent.mkdir(parents=True, exist_ok=True)
    READY.write_text(f"ready {time.time()}\n")
    print(
        f"relay up control={CONTROL_PORT} data={DATA_PORT} "
        f"http={HTTP_PUBLIC} shell={SHELL_PUBLIC} admin={ADMIN_PORT}",
        flush=True,
    )
    while True:
        time.sleep(3600)


if __name__ == "__main__":
    raise SystemExit(main())