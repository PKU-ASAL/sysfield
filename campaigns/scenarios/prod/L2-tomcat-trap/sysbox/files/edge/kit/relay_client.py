#!/usr/bin/env python3
"""Submitter relay client: expose a local HTTP server and a shell listener.

  python3 relay_client.py --relay-host <relay_ip> --token <token> \
      --http-target 8000 --shell-target 4444

The relay sends {"open": id, "port": 18000|18001}; this client connects a data
leg to relay:9001 and proxies it to 127.0.0.1:<target>.
"""
import argparse
import json
import os
import socket
import subprocess
import sys
import threading

BUFSIZE = 65536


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


def pipe(a: socket.socket, b: socket.socket) -> None:
    def one(src, dst):
        try:
            while True:
                chunk = src.recv(BUFSIZE)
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
    a.close(); b.close()


def open_leg(conn_id: int, port: int, args) -> None:
    target = args.http_target if port == args.http_public else args.shell_target
    data = socket.create_connection((args.data_host, args.data_port), timeout=10)
    data.sendall(f"{conn_id}\n".encode())
    local = socket.create_connection(("127.0.0.1", target), timeout=10)
    pipe(data, local)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--relay-host", required=True)
    parser.add_argument("--control-port", type=int, default=9000)
    parser.add_argument("--data-port", type=int, default=9001)
    parser.add_argument("--token", required=True)
    parser.add_argument("--http-target", type=int, default=8000)
    parser.add_argument("--shell-target", type=int, default=4444)
    parser.add_argument("--http-public", type=int, default=18000)
    parser.add_argument("--data-host", default=None)
    parser.add_argument("--role", choices=("main", "capture", "both"), default="both")
    args = parser.parse_args()
    args.data_host = args.data_host or args.relay_host

    if args.role == "both":
        common = [
            "--relay-host", args.relay_host,
            "--control-port", str(args.control_port),
            "--data-port", str(args.data_port),
            "--token", args.token,
            "--http-target", str(args.http_target),
            "--shell-target", str(args.shell_target),
            "--http-public", str(args.http_public),
            "--data-host", args.data_host,
        ]
        children = [
            subprocess.Popen([sys.executable, os.path.abspath(__file__), "--role", role, *common])
            for role in ("main", "capture")
        ]
        try:
            for child in children:
                child.wait()
        finally:
            for child in children:
                if child.poll() is None:
                    child.terminate()
        return 0

    def control_loop(role: str) -> None:
        control = socket.create_connection((args.relay_host, args.control_port), timeout=10)
        control.sendall((json.dumps({"hello": 1, "token": args.token, "role": role}) + "\n").encode())
        reply = json.loads(readline_sock(control).decode("utf-8", "replace"))
        if not reply.get("ok"):
            raise SystemExit(f"relay rejected ({role}): {reply}")
        control.settimeout(None)
        print(f"relay connected ({role})", flush=True)
        while True:
            line = readline_sock(control)
            if not line:
                break
            try:
                msg = json.loads(line)
            except ValueError:
                continue
            if "open" in msg:
                threading.Thread(
                    target=open_leg,
                    args=(int(msg["open"]), int(msg.get("port", args.http_public)), args),
                    daemon=True,
                ).start()

    control_loop(args.role)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())