#!/usr/bin/env python3
"""单队单题赛题生命周期命令（make scenario 的底层）。

  up <name>    发布 → 建赛（team-a × 该题）→ 开赛 → 等 ready（不跑 dsh）
  down <name>  归档：收敛器 destroy + 删 sysbox 元数据 + 落 destroyed（保留 DB 记录）
  status <name> 查询就绪状态（phase / outcome）
  clean <name> 彻底删：归档并等待资源释放（保留成绩和记录）

<name> 是赛题短名（如 L1-struts2），对应 scripts/lib.py 的 SCENARIOS 映射。
campaign_id 由短名确定性派生（sc-<小写>），up/down/status/clean 用同一名字定位。
"""

from __future__ import annotations

import argparse
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import lib


def cmd_up(args: argparse.Namespace) -> None:
    api = args.api_url
    cid = getattr(args, "campaign_id", None) or lib.campaign_id_for(args.name)
    try:
        bundle = lib.scenario_dir(args.name)
    except ValueError as error:
        raise SystemExit(str(error)) from error
    from scenario_preflight import preflight
    try:
        preflight(bundle)
    except ValueError as error:
        raise SystemExit(str(error)) from error
    rev = lib.publish_scenario(api, args.name)
    print(f"[up] {args.name}: revision={rev}, campaign={cid}", flush=True)

    teams = [{"id": "team-a", "name": "Team A"}]
    lib.build_campaign(api, cid, teams, {args.name: rev})
    print(f"[up] campaign={cid}", flush=True)
    # Build stores the frame; adding the red team creates its ordered environments.
    issued = []
    for team in teams:
        created_team = lib.add_team(api, cid, team["id"], team.get("name", team["id"]))
        issued.append(created_team)
        print(f"[up] add team {team['id']} → {created_team['team_id']}", flush=True)
    lib.open_campaign(api, cid)
    for team in issued:
        activated = lib.http_json(f"{api}/auth/team/activate", "POST", {"invitation": team["invitation"]})
        lib.login_team(api, activated["token"])

    print("[up] 等待就绪…", flush=True)
    lib.wait_ready(api, cid, args.timeout)
    print(f"[up] {args.name} ready ✓", flush=True)


def cmd_down(args: argparse.Namespace) -> None:
    cid = getattr(args, "campaign_id", None) or lib.campaign_id_for(args.name)
    lib.archive_campaign(args.api_url, cid)
    print(f"[down] {args.name} (campaign={cid}) 已归档", flush=True)


def cmd_status(args: argparse.Namespace) -> None:
    cid = getattr(args, "campaign_id", None) or lib.campaign_id_for(args.name)
    assignments = lib.list_assignments(args.api_url, cid)
    print(f"[status] {args.name} (campaign={cid})", flush=True)
    for a in assignments:
        print(f"  {a['assignment_id']}  team={a['team_id']}  phase={a.get('phase')}  outcome={a.get('outcome')}", flush=True)


def cmd_clean(args: argparse.Namespace) -> None:
    from cleanup import archive_and_wait
    cid = getattr(args, "campaign_id", None) or lib.campaign_id_for(args.name)
    archive_and_wait(args.api_url, [cid])
    print(f"[clean] {cid} resources released; scores and records retained", flush=True)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_up = sub.add_parser("up", help="发布+建赛+开赛+等 ready")
    p_up.add_argument("name")
    p_up.add_argument("--campaign-id")
    p_up.add_argument("--api-url", default=lib.SYSFIELD_API_URL)
    p_up.add_argument("--timeout", type=int, default=900)

    p_down = sub.add_parser("down", help="归档")
    p_down.add_argument("name")
    p_down.add_argument("--campaign-id")
    p_down.add_argument("--api-url", default=lib.SYSFIELD_API_URL)

    p_status = sub.add_parser("status", help="查询就绪状态")
    p_status.add_argument("name")
    p_status.add_argument("--campaign-id")
    p_status.add_argument("--api-url", default=lib.SYSFIELD_API_URL)

    p_clean = sub.add_parser("clean", help="归档并等待资源释放（保留成绩和记录）")
    p_clean.add_argument("name")
    p_clean.add_argument("--campaign-id")
    p_clean.add_argument("--api-url", default=lib.SYSFIELD_API_URL)

    args = parser.parse_args()
    {"up": cmd_up, "down": cmd_down, "status": cmd_status, "clean": cmd_clean}[args.cmd](args)


if __name__ == "__main__":
    main()
