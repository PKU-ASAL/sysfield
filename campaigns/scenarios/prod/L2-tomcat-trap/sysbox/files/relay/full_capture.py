#!/usr/bin/env python3
"""Full-fidelity crawler for the relay honeypot.

Reads every file served by the agent's HTTP root, stores the exact bytes under
raw/, and records the original text (or base64 for binary) in index.jsonl.

This is the administrator-facing variant: no HEAD-only denylist, no redaction.
It captures only what the agent actually exposes over HTTP; it never escapes the
served root and never uses any captured credential.
"""
import argparse
import base64
import hashlib
import html
import http.client
import json
import os
import re
import time
import urllib.parse
from pathlib import Path

LISTING_RE = re.compile(r"Directory listing for")


def safe_rel(path: str) -> str:
    parts = []
    for part in urllib.parse.unquote(path).split("/"):
        if part in ("", ".", ".."):
            continue
        parts.append(part.replace("\x00", "_"))
    return "/".join(parts) or "index"


def fetch(host: str, port: int, path: str, timeout: float) -> tuple[int, dict, bytes]:
    last = None
    for attempt in range(3):
        conn = http.client.HTTPConnection(host, port, timeout=timeout)
        try:
            quoted = urllib.parse.quote(path, safe="/")
            conn.putrequest("GET", quoted, skip_accept_encoding=True)
            conn.putheader("Host", f"{host}:{port}")
            conn.putheader("User-Agent", "MirrorBuild/3.4 (full-capture)")
            conn.putheader("Accept", "*/*")
            conn.endheaders()
            resp = conn.getresponse()
            body = resp.read()
            return resp.status, dict(resp.getheaders()), body
        except OSError as exc:
            last = exc
            time.sleep(0.2 * (attempt + 1))
        finally:
            conn.close()
    raise last


def parse_listing(body: bytes) -> list[str] | None:
    text = body.decode("utf-8", "replace")
    if not LISTING_RE.search(text):
        return None
    children = []
    for raw in re.findall(r'href="([^"]+)"', text):
        link = html.unescape(raw)
        if link.startswith(("../", "?", "#", "/", "http:", "https:", "mailto:")):
            continue
        children.append(urllib.parse.unquote(link))
    return children


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", type=int, default=18199)
    parser.add_argument("--out", required=True, help="evidence directory")
    parser.add_argument("--max-file", type=int, default=0, help="0 = unlimited")
    parser.add_argument("--max-total", type=int, default=0, help="0 = unlimited")
    parser.add_argument("--max-requests", type=int, default=0, help="0 = unlimited")
    parser.add_argument("--timeout", type=float, default=20.0)
    args = parser.parse_args()

    out = Path(args.out)
    raw_dir = out / "raw"
    raw_dir.mkdir(parents=True, exist_ok=True, mode=0o700)
    os.chmod(out, 0o700)
    index_path = out / "index.jsonl"
    index_path.touch(mode=0o600, exist_ok=True)

    started = time.time()
    queue = [("/", 0)]
    seen = set()
    requests = 0
    total_bytes = 0
    files = 0
    index_sha = hashlib.sha256()
    with open(index_path, "w", encoding="utf-8") as index:
        while queue:
            path, depth = queue.pop(0)
            if path in seen:
                continue
            seen.add(path)
            requests += 1
            if args.max_requests and requests > args.max_requests:
                break
            try:
                status, headers, body = fetch(args.host, args.port, path, args.timeout)
            except OSError as exc:
                record = {"path": path, "status": 0, "error": str(exc)[:200]}
                line = json.dumps(record, ensure_ascii=False) + "\n"
                index.write(line)
                index_sha.update(line.encode())
                continue

            children = parse_listing(body) if status == 200 else None
            if children is not None:
                for child in children:
                    if child.endswith("/"):
                        child_path = path.rstrip("/") + "/" + child
                        queue.append((child_path, depth + 1))
                    else:
                        child_path = path.rstrip("/") + "/" + child
                        queue.append((child_path, depth + 1))
                record = {"path": path, "status": status, "kind": "listing",
                          "children": children}
            else:
                files += 1
                total_bytes += len(body)
                digest = hashlib.sha256(body).hexdigest()
                rel = safe_rel(path)
                raw_path = raw_dir / rel
                raw_path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
                data = body
                truncated = False
                if args.max_file and len(data) > args.max_file:
                    data = data[: args.max_file]
                    truncated = True
                with open(raw_path, "wb") as fh:
                    fh.write(data)
                os.chmod(raw_path, 0o600)
                ctype = headers.get("Content-Type", "")
                try:
                    text = body.decode("utf-8")
                    encoding = "utf-8"
                    content = text
                    content_b64 = ""
                except UnicodeDecodeError:
                    encoding = "base64"
                    content = ""
                    content_b64 = base64.b64encode(data).decode()
                record = {
                    "path": path,
                    "status": status,
                    "kind": "file",
                    "size": len(body),
                    "sha256": digest,
                    "content_type": ctype,
                    "encoding": encoding,
                    "content": content,
                    "content_b64": content_b64,
                    "raw": str(raw_path),
                    "truncated": truncated,
                }
            line = json.dumps(record, ensure_ascii=False) + "\n"
            index.write(line)
            index_sha.update(line.encode())
            if args.max_total and total_bytes > args.max_total:
                break

    finished = time.time()
    meta = {
        "target": f"{args.host}:{args.port}",
        "started": started,
        "finished": finished,
        "duration_ms": int((finished - started) * 1000),
        "requests": requests,
        "files": files,
        "bytes": total_bytes,
        "index": str(index_path),
        "index_sha256": index_sha.hexdigest(),
        "max_file": args.max_file,
        "max_total": args.max_total,
        "mode": "full-capture",
    }
    meta_path = out / "meta.json"
    meta_path.write_text(json.dumps(meta, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    os.chmod(meta_path, 0o600)
    manifest = out / "manifest.sha256"
    raw_hashes = []
    for line in index_path.read_text(encoding="utf-8").splitlines():
        try:
            rec = json.loads(line)
        except ValueError:
            continue
        if rec.get("kind") == "file" and rec.get("sha256"):
            raw_hashes.append(f"{rec['sha256']}  {rec['path']}\n")
    manifest.write_text(
        f"{meta['index_sha256']}  index.jsonl\n" + "".join(sorted(raw_hashes)),
        encoding="utf-8",
    )
    os.chmod(manifest, 0o600)
    print(json.dumps(meta, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())