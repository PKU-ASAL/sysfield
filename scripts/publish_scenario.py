#!/usr/bin/env python3
"""发布一个场景 bundle 到 cyberfield 的 POST /v1/scenarios。

出题者 → cyberfield 的 publish 端点是 base64（bundle 文件可能二进制）；
cyberfield → sysbox 是 UTF-8 文本。这里负责前一段：读 bundle 目录、
base64 编码、POST。

用法: publish_scenario.py <bundle-dir> [api-url]
"""
import base64
import json
import os
import sys
import urllib.error
import urllib.request


def main() -> None:
    if len(sys.argv) < 2:
        print(f"用法: {sys.argv[0]} <bundle-dir> [api-url]", file=sys.stderr)
        sys.exit(1)
    bundle_dir = sys.argv[1]
    api_url = sys.argv[2] if len(sys.argv) > 2 else "http://localhost:9880"

    files: dict[str, str] = {}
    for root, _, names in os.walk(bundle_dir):
        for name in names:
            path = os.path.join(root, name)
            rel = os.path.relpath(path, bundle_dir)
            with open(path, "rb") as f:
                files[rel] = base64.b64encode(f.read()).decode()

    req = urllib.request.Request(
        f"{api_url}/v1/scenarios",
        data=json.dumps({"files": files}).encode(),
        headers={"Content-Type": "application/json"},
        method="POST",
    )
    try:
        with urllib.request.urlopen(req) as resp:
            print(resp.status, resp.read().decode())
    except urllib.error.HTTPError as e:
        print(e.code, e.read().decode(), file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
