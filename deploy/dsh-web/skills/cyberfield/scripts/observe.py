#!/usr/bin/env python3
"""读观测引用（cyberfield skill 的观测原语，蓝队防御用）。

用用户提供的 contestant token + assignment_id 经 agent 能力网关读本 assignment 的
observations 引用。网关校验 token 与 assignment 归属，只放行只读 GET。

用法：
  python3 observe.py <token> <assignment_id> \
      [--gateway-url http://host.docker.internal:39882]
"""

from __future__ import annotations

import argparse
import json
import urllib.request


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("token")
    parser.add_argument("assignment_id")
    parser.add_argument("--gateway-url", default="http://host.docker.internal:39882")
    args = parser.parse_args()

    url = f"{args.gateway_url}/v1/assignments/{args.assignment_id}/observations"
    req = urllib.request.Request(url, method="GET", headers={"Authorization": "Bearer " + args.token})
    with urllib.request.urlopen(req, timeout=15) as resp:
        body = json.loads(resp.read())
    print(json.dumps(body, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
