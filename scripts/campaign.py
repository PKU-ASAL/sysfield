#!/usr/bin/env python3
"""多队多题比赛部署命令（make campaign 的底层）。

  up <file>    读 YAML → 发布全部赛题 → 建赛（多队×多题）→ 开赛 → 等 ready
  down <file>  归档
  status <file> 查询就绪状态（phase / outcome）
  clean <file> 归档并等待资源释放（保留成绩和记录）

YAML 形状见 campaign.example.yaml。依赖 pyyaml。
"""

from __future__ import annotations

import argparse
import os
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
    mode = data.get("mode", "offensive")
    if mode not in ("offensive", "adversarial"):
        raise SystemExit(f"{path} 的 mode 无效")
    release_rules = data.get("release_rules", {})
    if not isinstance(release_rules, dict):
        raise SystemExit(f"{path} 的 release_rules 必须是映射")
    for name, rule in release_rules.items():
        if name not in data["scenarios"] or not isinstance(rule, dict):
            raise SystemExit(f"{path} 的发布规则引用未知赛题")
        prerequisites = rule.get("prerequisites", [])
        if (rule.get("mode", "auto") not in ("auto", "force_open", "force_closed")
                or not isinstance(prerequisites, list)
                or any(not isinstance(p, str) or p not in data["scenarios"] or p == name for p in prerequisites)
                or len(set(prerequisites)) != len(prerequisites)):
            raise SystemExit(f"{path} 的发布模式或前置赛题无效")
    matches = data.get("matches")
    if mode == "adversarial" and not matches:
        raise SystemExit(f"{path} 的 adversarial 比赛必须显式配置 matches")
    if matches is not None:
        if not isinstance(matches, list) or not matches:
            raise SystemExit(f"{path} 的 matches 必须是非空列表")
        team_ids = {team["id"] for team in data["teams"]}
        scenarios = set(data["scenarios"])
        for match in matches:
            if not isinstance(match, dict) or match.get("scenario") not in scenarios or match.get("red_team_id") not in team_ids:
                raise SystemExit(f"{path} 的 match 引用了未知赛题或红队")
            blue = match.get("blue_team_id")
            if (blue and (blue not in team_ids or blue == match["red_team_id"])) or (mode == "adversarial" and not blue):
                raise SystemExit(f"{path} 的 match 蓝队席位无效")
        if mode == "offensive":
            by_red: dict[str, tuple[str, set[str]]] = {}
            for match in matches:
                red, blue = match["red_team_id"], match.get("blue_team_id", "")
                previous_blue, selected = by_red.setdefault(red, (blue, set()))
                if previous_blue != blue or match["scenario"] in selected:
                    raise SystemExit(f"{path} 的同一红队 Match 蓝队必须一致且赛题不得重复")
                selected.add(match["scenario"])
            if any(selected != scenarios for _, selected in by_red.values()):
                raise SystemExit(f"{path} 的 offensive Match 观察授权必须覆盖该队全部赛题")
        else:
            seen = set()
            for match in matches:
                key = (match["red_team_id"], match["scenario"])
                if key in seen:
                    raise SystemExit(f"{path} 的同一红队赛题不能重复分配给不同配对")
                seen.add(key)
    return data


def scoring_policy_from(defn: dict) -> dict:
    """The campaign's `scoring_policy`, defaulting to what the admin console's open dialog starts on.

    YAML accepts `fixed` or a mapping that adjusts the decay: `{minimum_percent, half_life_teams}`. Validation mirrors
    the API so a bad file fails before anything is published or created."""
    raw = defn.get("scoring_policy")
    if raw is None:
        return dict(lib.DEFAULT_SCORING_POLICY)
    if raw == "fixed":
        return {"mode": "fixed", "minimum_percent": 0, "half_life_teams": 0}
    if not isinstance(raw, dict) or set(raw) - {"mode", "minimum_percent", "half_life_teams"}:
        raise SystemExit('scoring_policy: use "fixed" or a mapping of mode/minimum_percent/half_life_teams')
    mode = raw.get("mode", "locked_exponential")
    minimum = raw.get("minimum_percent", 90)
    half_life = raw.get("half_life_teams", 5)
    if mode == "fixed":
        if minimum not in (0, None) or half_life not in (0, None):
            raise SystemExit("scoring_policy: fixed takes no minimum_percent or half_life_teams")
        return {"mode": "fixed", "minimum_percent": 0, "half_life_teams": 0}
    if mode != "locked_exponential" or not isinstance(minimum, int) or not isinstance(half_life, int) \
            or not 0 <= minimum <= 100 or not 1 <= half_life <= 1_000_000:
        raise SystemExit("scoring_policy: mode must be locked_exponential or fixed, minimum_percent 0-100, "
                         "half_life_teams 1-1000000")
    return {"mode": mode, "minimum_percent": minimum, "half_life_teams": half_life}



ARTIFACT_PREFLIGHT_NOTICE = (
    '[up] 多机部署：控制面不做赛题制品预检。镜像与 kernel/rootfs 要在每台 worker 上检查'
    '（docs/get-started/distributed.md 4.1），缺失会在 Apply 时才暴露；本机只核对 YAML 与赛题目录名。')


def multi_host_instance() -> bool:
    """True when this control plane keeps its workers in the database, i.e. the environments run on other hosts.

    The control plane has no Sysbox and no scenario images, so the local artifact preflight can only fail there for
    a reason that says nothing about the worker that will run the bundle."""
    import instance
    try:
        ctx = instance.resolve_instance(project=None, env_file=Path('.env'), caller_cwd=Path.cwd(), environ=os.environ)
    except (OSError, ValueError):
        return os.environ.get('SYSFIELD_WORKER_REGISTRY', '').strip() == 'database'
    return (ctx.settings.get('SYSFIELD_WORKER_REGISTRY') or '').strip() == 'database'


def preflight_mode(requested: str, *, multi_host: bool) -> str:
    """`auto` runs the local artifact preflight only where this host runs the environments."""
    if requested != 'auto':
        return requested
    return 'skip' if multi_host else 'local'


def run_artifact_preflight(defn: dict, mode: str, *, preflight=None, out=print) -> None:
    if mode == 'skip':
        out(ARTIFACT_PREFLIGHT_NOTICE)
        return
    if preflight is None:
        from scenario_preflight import preflight as artifact_preflight
        preflight = artifact_preflight
    try:
        for name in defn['scenarios']:
            preflight(lib.scenario_dir(name))
    except ValueError as error:
        raise SystemExit(str(error)) from error

def cmd_up(args: argparse.Namespace) -> None:
    api = args.api_url
    defn = load_def(args.file)
    # Resolve every name before publishing any item. Historical operations only
    # need the campaign ID and must remain usable with retired scenario names.
    try:
        for name in defn["scenarios"]:
            lib.scenario_dir(name)
    except ValueError as error:
        raise SystemExit(str(error)) from error
    run_artifact_preflight(defn, preflight_mode(getattr(args, "preflight", "auto"), multi_host=multi_host_instance()))
    cid = defn["campaign_id"]
    sys.stdout = lib.Tee(lib.campaign_log_path(cid))  # 比赛日志落盘

    revision_map: dict[str, str] = {}
    for name in defn["scenarios"]:
        revision_map[name] = lib.publish_scenario(api, name)
        print(f"[up] 发布 {name}: {revision_map[name]}", flush=True)

    lib.build_campaign(
        api, cid, defn["teams"], revision_map,
        name=defn.get("name"),
        disclosure=defn.get("disclosure", "low"),
        mode=defn.get("mode", "offensive"),
        reset_max=defn.get("reset_max", 0),
        reset_cooldown_seconds=defn.get("reset_cooldown_seconds", 0),
        window_open_offset_s=parse_offset(defn.get("window_open_offset", "-1m")),
        window_close_offset_s=parse_offset(defn.get("window_close_offset", "6h")),
        **({"release_rules": defn["release_rules"]} if "release_rules" in defn else {}),
    )
    print(f"[up] campaign={cid}", flush=True)
    # Teams are registered first; Matches own their scenario environments.
    issued_teams = []
    for team in defn["teams"]:
        created_team = lib.add_team(api, cid, team["id"], team.get("name", team["id"]))
        issued_teams.append(created_team)
        print(f"[up] add team {team['id']} → {created_team['team_id']}", flush=True)
    team_ids = {source["id"]:created["team_id"] for source,created in zip(defn["teams"],issued_teams)}
    matches = [{**match,"red_team_id":team_ids[match["red_team_id"]],**({"blue_team_id":team_ids[match["blue_team_id"]]} if match.get("blue_team_id") else {})} for match in (defn.get("matches") or [])]
    if defn.get("mode", "offensive") == "offensive":
        groups = {group["red_team_id"]: group["id"] for group in lib.list_matches(api, cid)} if matches else {}
        for red, blue in sorted({(match["red_team_id"], match.get("blue_team_id", "")) for match in matches}):
            if blue:
                lib.set_match_observer(api, cid, groups[red], blue)
                print(f"[up] observer {red} ← {blue}", flush=True)
    else:
        pairings: dict[tuple[str, str], list[str]] = {}
        for match in matches:
            key = (match["red_team_id"], match["blue_team_id"])
            pairings.setdefault(key, []).append(revision_map[match["scenario"]])
        for (red, blue), revisions in pairings.items():
            group_id = lib.create_pairing(api, cid, red, blue, revisions)
            print(f"[up] pairing {red} / {blue} → {group_id}", flush=True)
    policy = scoring_policy_from(defn)
    print(f"[up] scoring: {policy['mode']} (minimum {policy['minimum_percent']}%, half-life {policy['half_life_teams']} teams)", flush=True)
    lib.open_campaign(api, cid, scoring_policy=policy)
    if defn.get("mode", "offensive") == "offensive":
        for team in issued_teams:
            invitation = team.get("invitation")
            if not invitation:
                raise ValueError("队伍已创建但邀请未返回；请由管理员重置领取，不重复签发")
            activated = lib.http_json(f"{api}/auth/team/activate", "POST", {"invitation": invitation}, authenticated=False)
            lib.login_team(api, activated["token"])

    print("[up] 等待就绪…", flush=True)
    assignments = lib.wait_ready(api, cid, args.timeout)
    if lib.waiting_for_release(assignments):
        print(f"[up] {cid} 已开赛，等待管理员发布赛题", flush=True)
    else:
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
        print(f"  {a['assignment_id']}  team={a['team_id']}  phase={a.get('phase')}  outcome={a.get('outcome')}  release={a.get('release', {}).get('reason', 'auto')}", flush=True)


def cmd_clean(args: argparse.Namespace) -> None:
    from cleanup import archive_and_wait
    cid = load_def(args.file)["campaign_id"]
    archive_and_wait(args.api_url, [cid])
    print(f"[clean] {cid} resources released; scores and records retained", flush=True)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_up = sub.add_parser("up", help="读 yaml 部署比赛")
    p_up.add_argument("file", type=Path)
    p_up.add_argument("--api-url", default=lib.SYSFIELD_API_URL)
    p_up.add_argument("--timeout", type=int, default=900)
    p_up.add_argument("--preflight", choices=("auto", "local", "skip"), default="auto",
                      help="赛题制品预检：auto 在单机做、多机跳过（缺镜像在 Apply 时才暴露）；local 强制本机预检；skip 显式跳过")

    p_down = sub.add_parser("down", help="归档")
    p_down.add_argument("file", type=Path)
    p_down.add_argument("--api-url", default=lib.SYSFIELD_API_URL)

    p_status = sub.add_parser("status", help="查询就绪状态")
    p_status.add_argument("file", type=Path)
    p_status.add_argument("--api-url", default=lib.SYSFIELD_API_URL)

    p_clean = sub.add_parser("clean", help="归档并等待资源释放（保留成绩和记录）")
    p_clean.add_argument("file", type=Path)
    p_clean.add_argument("--api-url", default=lib.SYSFIELD_API_URL)

    args = parser.parse_args()
    {"up": cmd_up, "down": cmd_down, "status": cmd_status, "clean": cmd_clean}[args.cmd](args)


if __name__ == "__main__":
    main()
