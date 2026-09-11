#!/usr/bin/env python3
"""接入 CyberField 靶场（cyberfield skill 的接入原语）。

用用户提供的 contestant token 和 assignment_id 调平台，拿 WireGuard 配置 + 题面，
`wg-quick up` 拨号进环境网段。token 是「谁」、assignment_id 是「哪个靶场」，二者
是唯一的 team 差异；本脚本通用、不内嵌任何 team 信息。

用法：
  python3 access.py <token> <assignment_id> \
      [--cyberfield-url http://host.docker.internal:39880]
"""

from __future__ import annotations

import argparse
import json
import subprocess
import sys
import urllib.error
import urllib.request
from pathlib import Path

WG_IFACE = "cf0"


def http_json(url: str, method: str = "GET", body: dict | None = None, token: str = "") -> dict:
    data = json.dumps(body).encode() if body is not None else None
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(url, data=data, method=method, headers=headers)
    try:
        with urllib.request.urlopen(req, timeout=15) as resp:
            raw = resp.read().decode()
            return json.loads(raw) if raw else {}
    except urllib.error.HTTPError as e:
        raise SystemExit(f"{method} {url} -> {e.code}: {e.read().decode()}") from e


def wg_up(config: str, iface: str = WG_IFACE) -> None:
    conf_path = Path(f"/etc/wireguard/{iface}.conf")
    conf_path.parent.mkdir(parents=True, exist_ok=True)
    subprocess.run(["tee", str(conf_path)], input=config.encode(), check=True, stdout=subprocess.DEVNULL)
    subprocess.run(["wg-quick", "up", iface], check=True)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("token")
    parser.add_argument("assignment_id")
    parser.add_argument("--cyberfield-url", default="http://host.docker.internal:39880")
    args = parser.parse_args()

    pkg = http_json(
        f"{args.cyberfield_url}/v1/contestant/assignments/{args.assignment_id}/package",
        method="POST", token=args.token,
    )
    wg_config = pkg.get("wireguard_config")
    if not wg_config:
        raise SystemExit(f"接入包未返回 wireguard_config：{pkg}")

    wg_up(wg_config)

    task = pkg.get("task") or ""
    print("接入成功，已拨号进环境网段。")
    print("题面：")
    print(task or "(接入包无题面)")


if __name__ == "__main__":
    main()
