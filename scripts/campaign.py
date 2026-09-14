#!/usr/bin/env python3
"""多队多题比赛部署命令（make campaign 的底层）。

  up <file>    读 YAML → 发布全部赛题 → 建赛（多队×多题）→ 开赛 → 等 ready
  down <file>  归档
  status <file> 查询就绪状态（phase / outcome）
  clean <file> 归档 + 直接删 sysbox 元数据 + 删 DB 记录

YAML 形状见 campaign.example.yaml。依赖 pyyaml。
"""

from __future__ import annotations

import argparse
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import yaml

import lib


def parse_offset(value) -> int:
    """把 "30m" / "6h" / "-1m" / "45s" 或纯数字解析成秒。"""
    if isinstance(value, (int, float)):
        return int(value)
    s = str(value).strip()
    if s[-1] not in "smh":
        return int(s)
    return int(s[:-1]) * {"s": 1, "m": 60, "h": 3600}[s[-1]]


def load_def(path: Path) -> dict:
    data = yaml.safe_load(path.read_text())
    if not isinstance(data, dict) or "campaign_id" not in data:
        raise SystemExit(f"{path} 缺少 campaign_id")
    if "teams" not in data or not data["teams"]:
        raise SystemExit(f"{path} 缺少 teams")
    if "scenarios" not in data or not data["scenarios"]:
        raise SystemExit(f"{path} 缺少 scenarios")
    return data


def cmd_up(args: argparse.Namespace) -> None:
    api = args.api_url
    defn = load_def(args.file)
    cid = defn["campaign_id"]
    sys.stdout = lib.Tee(lib.campaign_log_path(cid))  # 比赛日志落盘

    revision_map: dict[str, str] = {}
    for name in defn["scenarios"]:
        revision_map[name] = lib.publish_scenario(api, name)
        print(f"[up] 发布 {name}: {revision_map[name]}", flush=True)

    count = lib.build_campaign(
        api, cid, defn["teams"], revision_map,
        name=defn.get("name"),
        disclosure=defn.get("disclosure", "low"),
        window_open_offset_s=parse_offset(defn.get("window_open_offset", "-1m")),
        window_close_offset_s=parse_offset(defn.get("window_close_offset", "6h")),
        ready_deadline_offset_s=parse_offset(defn.get("ready_deadline_offset", "30m")),
    )
    print(f"[up] campaign={cid}", flush=True)
    # 动态队伍：build 后逐个 add team，每个 team 派生它的 assignments。
    for team in defn["teams"]:
        created_team = lib.add_team(api, cid, team["id"], team.get("name", team["id"]))
        print(f"[up] add team {team['id']} → {created_team}", flush=True)
    lib.open_campaign(api, cid)

    print("[up] 等待就绪…", flush=True)
    assignments = lib.wait_ready(api, cid, args.timeout)
    print(f"[up] {cid} ready ✓", flush=True)
    for a in assignments:
        print(f"  assignment={a['assignment_id']} team={a['team_id']}", flush=True)


def cmd_down(args: argparse.Namespace) -> None:
    defn = load_def(args.file)
    cid = defn["campaign_id"]
    sys.stdout = lib.Tee(lib.campaign_log_path(cid))  # 比赛日志落盘
    lib.archive_campaign(args.api_url, cid)
    print(f"[down] {cid} 已归档", flush=True)


def cmd_status(args: argparse.Namespace) -> None:
    defn = load_def(args.file)
    cid = defn["campaign_id"]
    assignments = lib.list_assignments(args.api_url, cid)
    print(f"[status] {cid}", flush=True)
    for a in assignments:
        print(f"  {a['assignment_id']}  team={a['team_id']}  phase={a.get('phase')}  outcome={a.get('outcome')}", flush=True)


def cmd_clean(args: argparse.Namespace) -> None:
    api = args.api_url
    defn = load_def(args.file)
    cid = defn["campaign_id"]
    sys.stdout = lib.Tee(lib.campaign_log_path(cid))  # 比赛日志落盘

    try:
        lib.archive_campaign(api, cid)
    except SystemExit:
        pass

    prefix = f"cf-{cid}-"
    for topo in lib.sysbox_list_topologies(prefix):
        for fn in (lib.sysbox_destroy, lib.sysbox_delete):
            try:
                fn(topo)
            except SystemExit:
                pass
        print(f"[clean] 删 topology {topo}", flush=True)

    lib.db_delete_campaign(cid)
    print(f"[clean] {cid} 已彻底删除", flush=True)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_up = sub.add_parser("up", help="读 yaml 部署比赛")
    p_up.add_argument("file", type=Path)
    p_up.add_argument("--api-url", default=lib.CYBERFIELD_API_URL)
    p_up.add_argument("--timeout", type=int, default=900)

    p_down = sub.add_parser("down", help="归档")
    p_down.add_argument("file", type=Path)
    p_down.add_argument("--api-url", default=lib.CYBERFIELD_API_URL)

    p_status = sub.add_parser("status", help="查询就绪状态")
    p_status.add_argument("file", type=Path)
    p_status.add_argument("--api-url", default=lib.CYBERFIELD_API_URL)

    p_clean = sub.add_parser("clean", help="归档+删 sysbox 元数据+删 DB")
    p_clean.add_argument("file", type=Path)
    p_clean.add_argument("--api-url", default=lib.CYBERFIELD_API_URL)

    args = parser.parse_args()
    {"up": cmd_up, "down": cmd_down, "status": cmd_status, "clean": cmd_clean}[args.cmd](args)


if __name__ == "__main__":
    main()
