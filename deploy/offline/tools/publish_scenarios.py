#!/usr/bin/env python3
"""Publish official test-* scenarios from a self-contained offline bundle."""
from __future__ import annotations

import argparse
import base64
import getpass
import http.cookiejar
import json
import os
import urllib.parse
import urllib.request
from pathlib import Path


def request(opener, url, method="GET", body=None, headers=None):
    request_headers = {"Content-Type": "application/json", **(headers or {})}
    request = urllib.request.Request(url, method=method, headers=request_headers)
    if body is not None:
        request.data = json.dumps(body).encode()
    with opener.open(request, timeout=60) as response:
        raw = response.read().decode()
        return json.loads(raw) if raw else {}


def files_for(path: Path) -> dict[str, str]:
    files = {}
    for file in sorted(path.rglob("*")):
        if file.is_file() and not file.is_symlink():
            files[file.relative_to(path).as_posix()] = base64.b64encode(file.read_bytes()).decode()
    if not any(name.startswith("sysbox/") for name in files):
        raise ValueError(f"scenario has no sysbox files: {path}")
    return files


def login(opener, api_url: str, cookie_file: Path | None) -> None:
    origin = os.environ.get("AUTH_ORIGIN") or os.environ.get("CYBERFIELD_AUTH_ORIGIN") or f"{urllib.parse.urlsplit(api_url).scheme}://{urllib.parse.urlsplit(api_url).netloc}"
    username = os.environ.get("LOCAL_ADMIN_USERNAME")
    if not username:
        if cookie_file and cookie_file.is_file():
            return
        username = input("管理员用户名: ")
    password = os.environ.get("LOCAL_ADMIN_PASSWORD") or getpass.getpass("管理员密码: ")
    request(opener, api_url.rstrip("/") + "/auth/local/login", "POST", {"username": username, "password": password}, {"Origin": origin})


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--api-url", required=True)
    parser.add_argument("--scenario-root", type=Path, required=True)
    parser.add_argument("--cookie-file", type=Path)
    args = parser.parse_args()
    jar = http.cookiejar.MozillaCookieJar(str(args.cookie_file)) if args.cookie_file else http.cookiejar.CookieJar()
    opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
    if args.cookie_file and args.cookie_file.is_file():
        jar.load(ignore_discard=True)
    login(opener, args.api_url, args.cookie_file)
    origin = os.environ.get("AUTH_ORIGIN") or os.environ.get("CYBERFIELD_AUTH_ORIGIN") or f"{urllib.parse.urlsplit(args.api_url).scheme}://{urllib.parse.urlsplit(args.api_url).netloc}"
    session = request(opener, args.api_url.rstrip("/") + "/auth/session")
    headers = {"Origin": origin, "X-CSRF-Token": session["csrf_token"]}
    for scenario in sorted(path for path in args.scenario_root.glob("test-*") if path.is_dir()):
        result = request(opener, args.api_url.rstrip("/") + "/v1/scenarios", "POST", {"files": files_for(scenario)}, headers)
        print(f"[publish] {scenario.name}: {result.get('revision_id', '?')}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
