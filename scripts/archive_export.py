#!/usr/bin/env python3
"""Download one completed archived Campaign export with HTTP byte-range resume."""

import argparse
import hashlib
import os
from pathlib import Path
import re
import sys
from urllib.error import HTTPError
from urllib.request import Request, urlopen


def download(base_url: str, export_id: str, token: str, output: Path) -> None:
    if not re.fullmatch(r"[0-9a-fA-F-]{36}", export_id):
        raise ValueError("invalid export ID")
    output.parent.mkdir(parents=True, exist_ok=True)
    part = output.with_name(output.name + ".part")
    meta = output.with_name(output.name + ".part.etag")
    offset = part.stat().st_size if part.exists() else 0
    etag = meta.read_text().strip() if offset and meta.exists() else ""
    if offset and not etag:
        raise ValueError("partial download has no ETag; remove the .part file to restart")
    headers = {"Authorization": "Bearer " + token}
    if offset:
        headers["Range"] = f"bytes={offset}-"
        headers["If-Range"] = etag
    request = Request(f"{base_url.rstrip('/')}/v1/archive-exports/{export_id}/artifact", headers=headers)
    try:
        response = urlopen(request, timeout=60)
    except HTTPError as error:
        if error.code != 416 or not offset:
            raise
        total = error.headers.get("Content-Range", "")
        if total != f"bytes */{offset}":
            raise
        response = None
    if response is not None:
        with response:
            server_etag = response.headers.get("ETag", "")
            if not re.fullmatch(r'"[0-9a-f]{64}"', server_etag):
                raise ValueError("server did not provide a SHA-256 ETag")
            if offset and response.status != 206:
                raise ValueError("server did not honor the resume range")
            if offset:
                content_range = re.fullmatch(r"bytes (\d+)-(\d+)/(\d+)", response.headers.get("Content-Range", ""))
                if not content_range or int(content_range.group(1)) != offset:
                    raise ValueError("unexpected Content-Range")
            if etag and server_etag != etag:
                raise ValueError("artifact ETag changed")
            if not offset:
                meta.write_text(server_etag + "\n")
                os.chmod(meta, 0o600)
            flags = os.O_WRONLY | os.O_CREAT | (os.O_APPEND if offset else os.O_TRUNC)
            fd = os.open(part, flags, 0o600)
            with os.fdopen(fd, "ab" if offset else "wb") as target:
                while chunk := response.read(1024 * 1024):
                    target.write(chunk)
                target.flush()
                os.fsync(target.fileno())
            etag = server_etag
    digest = hashlib.sha256()
    with part.open("rb") as source:
        while chunk := source.read(1024 * 1024):
            digest.update(chunk)
    if '"' + digest.hexdigest() + '"' != etag:
        raise ValueError("download is incomplete or SHA-256 does not match")
    os.replace(part, output)
    meta.unlink(missing_ok=True)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--export-id", required=True)
    parser.add_argument("--token-file", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    try:
        download(args.base_url, args.export_id, args.token_file.read_text().strip(), args.output)
    except (HTTPError, OSError, ValueError) as error:
        print(f"archive export: {error}", file=sys.stderr)
        return 1
    print(args.output)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
