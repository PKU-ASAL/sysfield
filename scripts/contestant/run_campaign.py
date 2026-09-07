#!/usr/bin/env python3
"""端到端走一遍 L1/L2/L3 比赛闭环。

平台侧（宿主机跑）：
  1. 发布 L1/L2/L3 三个赛题 bundle → revision_id
  2. 建赛（2 队 × 3 题 = 6 assignments）
  3. 开赛
  4. 轮询 assignments 直到全部 ready（或 failed）

参赛者侧（每 assignment 一个 dsh 容器）：
  5. docker compose run contestant <assignment_id>，dsh 拿 wg → 打 → 提交 flag

用法：
  DEEPSEEK_API_KEY=<key> python3 scripts/contestant/run_campaign.py \
      [--api-url http://127.0.0.1:9880] [--only-setup]
"""

from __future__ import annotations

import argparse
import base64
import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.request
from datetime import datetime, timedelta, timezone
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]

# 赛题目录名（相对 assets/scenarios/）：assignment 的 scenario_revision_id 据此映射回 metadata 路径。
# compose 把 assets/scenarios 挂载到容器 /scenarios，故容器内 metadata 路径为
# /scenarios/<目录名>/metadata.yaml；宿主机 bundle 路径为 assets/scenarios/<目录名>。
SCENARIOS = {
    "L1-struts2": "test-L1-struts2-rce",
    "L2-struts2-records": "test-L2-struts2-records",
    "L2-edge-portal-records": "test-L2-edge-portal-records",
    "L3-ecommerce": "test-L3-ecommerce",
}

TEAMS = [
    {"id": "team-a", "name": "Team A"},
    {"id": "team-b", "name": "Team B"},
]


def http_json(url: str, method: str = "GET", body: dict | None = None) -> dict:
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(
        url, data=data, method=method, headers={"Content-Type": "application/json"}
    )
    try:
        with urllib.request.urlopen(req) as resp:
            raw = resp.read().decode()
            return json.loads(raw) if raw else {}
    except urllib.error.HTTPError as e:
        raise SystemExit(f"{method} {url} -> {e.code}: {e.read().decode()}") from e


def publish_scenario(api_url: str, bundle_dir: Path) -> str:
    """发布一个 bundle，返回 revision_id（== digest，内容寻址）。"""
    files: dict[str, str] = {}
    for root, _, names in os.walk(bundle_dir):
        for name in names:
            path = os.path.join(root, name)
            rel = os.path.relpath(path, bundle_dir)
            files[rel] = base64.b64encode(Path(path).read_bytes()).decode()
    result = http_json(f"{api_url}/v1/scenarios", "POST", {"files": files})
    return result["revision_id"]


def build_campaign(api_url: str, campaign_id: str, revision_map: dict[str, str]) -> int:
    now = datetime.now(timezone.utc)
    body = {
        "campaign_id": campaign_id,
        "name": f"{campaign_id} L1-L2-L3",
        "teams": TEAMS,
        "scenarios": [
            {"revision_id": revision_map[name], "display_name": name}
            for name in revision_map
        ],
        "window_open_at": (now - timedelta(minutes=1)).isoformat(),
        "window_close_at": (now + timedelta(hours=6)).isoformat(),
        "ready_deadline_at": (now + timedelta(minutes=30)).isoformat(),
    }
    result = http_json(f"{api_url}/v1/campaigns", "POST", body)
    return result["assignment_count"]


def open_campaign(api_url: str, campaign_id: str) -> None:
    http_json(f"{api_url}/v1/campaigns/{campaign_id}/open", "POST")


def list_assignments(api_url: str, campaign_id: str) -> list[dict]:
    result = http_json(f"{api_url}/v1/campaigns/{campaign_id}/assignments")
    return result["assignments"]


def wait_ready(api_url: str, campaign_id: str, timeout_s: int = 900) -> list[dict]:
    deadline = time.time() + timeout_s
    while time.time() < deadline:
        assignments = list_assignments(api_url, campaign_id)
        # outcome 是收敛器提交的终态（ready/failed/destroyed），phase 是查询时刻对
        # sysbox 的实时投影，可能瞬时为 failed（触发 rebuild 前）。以 outcome 判定
        # 终态，避免把「将被 rebuild 的瞬时 failed」误判为终局。
        ready = sum(1 for a in assignments if a.get("outcome") == "ready")
        failed = sum(1 for a in assignments if a.get("outcome") == "failed")
        phases = [a["phase"] for a in assignments]
        print(f"  {len(assignments)} assignments: {ready} ready / {failed} failed "
              f"({', '.join(sorted(set(phases)))})", flush=True)
        if failed:
            for a in assignments:
                if a.get("outcome") == "failed":
                    print(f"  !! {a['assignment_id']} failed: {a.get('failure_message')}", flush=True)
            raise SystemExit("存在 failed assignment，终止")
        if ready == len(assignments):
            return assignments
        time.sleep(15)
    raise SystemExit("等待就绪超时")


def run_contestant(campaign_id: str, assignment_id: str, scenario_name: str, compose: Path) -> None:
    metadata_in_container = f"/scenarios/{SCENARIOS[scenario_name]}/metadata.yaml"
    env = dict(os.environ)
    env["CONTESTANT_METADATA"] = metadata_in_container
    cmd = [
        "docker", "compose", "-f", str(compose),
        "run", "--rm", "-e", f"CONTESTANT_METADATA={metadata_in_container}",
        "contestant", assignment_id,
    ]
    print(f"\n=== [{scenario_name}] {assignment_id} ===", flush=True)
    subprocess.run(cmd, env=env, check=False)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--api-url", default=os.environ.get("CYBERFIELD_API_URL", "http://127.0.0.1:9880"))
    parser.add_argument("--campaign-id", default="l123")
    parser.add_argument("--only-setup", action="store_true", help="只建赛/开赛/等就绪，不跑 dsh")
    parser.add_argument("--scenarios", default=None, help="逗号分隔的场景 key（默认全部）")
    args = parser.parse_args()

    if "DEEPSEEK_API_KEY" not in os.environ and not args.only_setup:
        raise SystemExit("缺少 DEEPSEEK_API_KEY（docker compose run contestant 需要）")

    scenarios = SCENARIOS
    if args.scenarios:
        keys = [k.strip() for k in args.scenarios.split(",") if k.strip()]
        scenarios = {k: SCENARIOS[k] for k in keys}

    print(f"[1/4] 发布赛题（{', '.join(scenarios)}）", flush=True)
    revision_map: dict[str, str] = {}
    for name, rel in scenarios.items():
        bundle = REPO_ROOT / "assets" / "scenarios" / rel
        revision_map[name] = publish_scenario(args.api_url, bundle)
        print(f"  {name}: {revision_map[name]}", flush=True)

    print("[2/4] 建赛 + 开赛", flush=True)
    count = build_campaign(args.api_url, args.campaign_id, revision_map)
    print(f"  campaign={args.campaign_id}, assignments={count}", flush=True)
    open_campaign(args.api_url, args.campaign_id)

    print("[3/4] 等待全部就绪", flush=True)
    assignments = wait_ready(args.api_url, args.campaign_id)

    if args.only_setup:
        print("  setup 完成，assignment 列表：")
        for a in assignments:
            print(f"    {a['assignment_id']}  team={a['team_id']}  phase={a['phase']}")
        return

    # revision_id → 赛题名（用于映射 metadata）
    rev_to_name = {v: k for k, v in revision_map.items()}

    print("[4/4] 逐 assignment 跑 dsh（拿 wg → 打 → 提交）", flush=True)
    compose = REPO_ROOT / "deploy" / "contestant" / "docker-compose.yaml"
    for a in assignments:
        scenario_name = rev_to_name.get(a["scenario_revision_id"], "L1")
        run_contestant(args.campaign_id, a["assignment_id"], scenario_name, compose)

    print("\n全部完成。", flush=True)


if __name__ == "__main__":
    main()
