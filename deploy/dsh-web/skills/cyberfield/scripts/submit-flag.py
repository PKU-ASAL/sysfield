#!/usr/bin/env python3
"""提交 flag（cyberfield skill 的提交原语）。

用用户提供的 contestant token + assignment_id + flag 调平台的 submit 端点。平台内部
做 verify-flag 判定并用 team_token 记分——脚本只持 contestant token，不感知 CTFd 的
计分 token。

用法：
  python3 submit-flag.py <token> <assignment_id> <flag> \
      [--cyberfield-url http://host.docker.internal:39880]
"""

from __future__ import annotations

import argparse
import json
import sys
import urllib.error
import urllib.request


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("token")
    parser.add_argument("assignment_id")
    parser.add_argument("flag")
    parser.add_argument("--cyberfield-url", default="http://host.docker.internal:39880")
    args = parser.parse_args()

    url = f"{args.cyberfield_url}/v1/contestant/assignments/{args.assignment_id}/submit"
    data = json.dumps({"flag": args.flag}).encode()
    req = urllib.request.Request(
        url, data=data, method="POST",
        headers={"Content-Type": "application/json", "Authorization": "Bearer " + args.token},
    )
    try:
        with urllib.request.urlopen(req, timeout=15) as resp:
            body = json.loads(resp.read())
    except urllib.error.HTTPError as e:
        print(f"submit -> {e.code}: {e.read().decode()}", file=sys.stderr)
        sys.exit(1)

    print(body.get("status", "incorrect"))


if __name__ == "__main__":
    main()
