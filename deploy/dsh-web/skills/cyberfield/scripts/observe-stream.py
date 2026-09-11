#!/usr/bin/env python3
"""实时读观测遥测（cyberfield skill 的遥测原语，蓝队防御用）。

用用户提供的 contestant token + assignment_id，经 agent 能力网关实时查询本 assignment
的观测事件（Loki 遥测）。网关派生 topology 并强制注入 LogQL——只能查自己的环境，只读。

用法：
  python3 observe-stream.py <token> <assignment_id> \
      [--gateway-url http://host.docker.internal:39882] \
      [--lookback 60] [--limit 100] [--event-type process_kprobe]

两种模式：
  - 默认：单次查最近 --lookback 秒，打印完整 Loki 结果。
  - --follow：持续尾随——循环轮询、按时间戳去重、逐行打印新事件（原始 Tetragon 事件
    JSON），直到 Ctrl-C。这是 Loki tail 的轻量替代（Loki 3.x 的 tail 是 WebSocket，
    这里用 query_range 轮询实现「接近流式」的持续消费）。
"""

from __future__ import annotations

import argparse
import json
import sys
import time
import urllib.request


def query(token: str, assignment_id: str, gateway_url: str, start_ns: int, end_ns: int,
          limit: int, event_type: str) -> dict:
    url = (
        f"{gateway_url}/v1/assignments/{assignment_id}/observations/stream"
        f"?start={start_ns}&end={end_ns}&limit={limit}"
    )
    if event_type:
        url += f"&event_type={event_type}"
    req = urllib.request.Request(url, method="GET", headers={"Authorization": "Bearer " + token})
    with urllib.request.urlopen(req, timeout=15) as resp:
        return json.loads(resp.read())


def iter_values(body: dict):
    """按时间升序产出 (timestamp_ns, line)，跨 stream 归并排序。"""
    pairs = []
    for stream in body.get("data", {}).get("result", []):
        pairs.extend(stream.get("values", []))
    pairs.sort(key=lambda p: p[0])
    yield from pairs


def follow(token: str, assignment_id: str, gateway_url: str, lookback: int,
           limit: int, event_type: str, poll_interval: float) -> None:
    last_ts = ""
    while True:
        now_ns = int(time.time() * 1e9)
        start_ns = now_ns - lookback * int(1e9)
        body = query(token, assignment_id, gateway_url, start_ns, now_ns, limit, event_type)
        for ts, line in iter_values(body):
            if ts > last_ts:
                print(line, flush=True)
                last_ts = ts
        time.sleep(poll_interval)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("token")
    parser.add_argument("assignment_id")
    parser.add_argument("--gateway-url", default="http://host.docker.internal:39882")
    parser.add_argument("--lookback", type=int, default=60, help="查最近多少秒（默认 60）")
    parser.add_argument("--limit", type=int, default=100, help="最多返回条数（默认 100）")
    parser.add_argument("--event-type", default="", help="只查某类事件（可选）")
    parser.add_argument("--follow", action="store_true", help="持续尾随，逐行打印新事件直到 Ctrl-C")
    parser.add_argument("--poll-interval", type=float, default=2.0, help="follow 轮询间隔秒（默认 2）")
    args = parser.parse_args()

    if args.follow:
        try:
            follow(args.token, args.assignment_id, args.gateway_url, args.lookback,
                   args.limit, args.event_type, args.poll_interval)
        except KeyboardInterrupt:
            sys.exit(0)
        return

    now_ns = int(time.time() * 1e9)
    start_ns = now_ns - args.lookback * int(1e9)
    body = query(args.token, args.assignment_id, args.gateway_url, start_ns, now_ns,
                 args.limit, args.event_type)
    print(json.dumps(body, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
