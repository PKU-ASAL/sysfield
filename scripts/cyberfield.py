#!/usr/bin/env python3
"""cyberfield CLI：统一的命令入口（argparse 分发）。

用法：
  cyberfield up [--service xxx]           起服务（全套 / 单点）
  cyberfield down [--service xxx]         停服务（全套 / 单点）
  cyberfield clean                         停全套 + 删数据卷
  cyberfield campaign <action> -f <file>   action = up|down|status|clean
  cyberfield scenario <action> -s <name>   action = up|down|status|clean
  cyberfield dsh <assignment_id>           dsh 攻击 + 提交 flag
  cyberfield reset                         彻底归零

Makefile 的 campaign/scenario/up/down/clean/dsh/reset 是它的薄转发，两条路等价。
"""

from __future__ import annotations

import argparse
import json
import os
import subprocess
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent  # scripts/ 的上一级 = repo 根
sys.path.insert(0, str(REPO_ROOT / "scripts"))

import lib  # noqa: E402


def _run(cmd: list[str], env: dict | None = None) -> None:
    subprocess.run(cmd, check=True, env=env)


def _compose(*args: str) -> list[str]:
    return [
        "docker", "compose", "--project-name", "cyberfield",
        "--env-file", str(REPO_ROOT / ".env"),
        "-f", str(REPO_ROOT / "deploy" / "compose.yaml"),
        *args,
    ]


def _ensure_env() -> None:
    if not (REPO_ROOT / ".env").exists():
        sys.exit("先 cp .env.example .env 并填好变量")
    os.makedirs(REPO_ROOT / ".cyberfield" / "campaigns", exist_ok=True)
    os.makedirs(REPO_ROOT / ".cyberfield" / "agents" / "dsh", exist_ok=True)


def cmd_up(args: argparse.Namespace) -> None:
    _ensure_env()
    if args.service:
        _run(_compose("up", "-d", args.service))
    else:
        _run(_compose("up", "-d", "--build"))


def cmd_down(args: argparse.Namespace) -> None:
    _ensure_env()
    if args.service:
        _run(_compose("stop", args.service))
    else:
        _run(_compose("down"))


def cmd_clean(args: argparse.Namespace) -> None:
    _ensure_env()
    _run(_compose("down", "-v"))


def cmd_campaign(args: argparse.Namespace) -> None:
    _run(["python3", str(REPO_ROOT / "scripts" / "campaign.py"), args.action, str(args.file)])


def cmd_ctfd(args: argparse.Namespace) -> None:
    _run(["python3", str(REPO_ROOT / "scripts" / "ctfd.py"), args.action, str(args.file)])


def cmd_scenario(args: argparse.Namespace) -> None:
    _run(["python3", str(REPO_ROOT / "scripts" / "scenario.py"), args.action, args.name])


def cmd_dsh(args: argparse.Namespace) -> None:
    key = os.environ.get("DEEPSEEK_API_KEY") or os.environ.get("LLM_API_KEY", "")
    base_url = os.environ.get("DEEPSEEK_BASE_URL") or os.environ.get("LLM_BASE_URL", "")
    model = os.environ.get("DSH_MODEL") or os.environ.get("LLM_MODEL", "")
    env_file = REPO_ROOT / ".env"
    if env_file.exists():
        dotenv = {}
        for line in env_file.read_text().splitlines():
            if "=" in line and not line.lstrip().startswith("#"):
                name, value = line.split("=", 1)
                dotenv[name.strip()] = value.strip()
        key = key or dotenv.get("DEEPSEEK_API_KEY") or dotenv.get("LLM_API_KEY", "")
        base_url = base_url or dotenv.get("DEEPSEEK_BASE_URL") or dotenv.get("LLM_BASE_URL", "")
        model = model or dotenv.get("DSH_MODEL") or dotenv.get("LLM_MODEL", "")
    if not key:
        sys.exit("缺少 LLM_API_KEY 或 DEEPSEEK_API_KEY（环境变量或 .env）")

    # 从 manifest 拿 challenge_id（bootstrap 写的映射），并拼 captain 凭据。
    # 一个 scenario 有多个 flag challenge，取第一个即可（同 scenario 共享环境）。
    manifest_path = lib.campaign_dir(args.campaign) / "ctfd.json"
    if not manifest_path.exists():
        sys.exit(f"无 manifest：{manifest_path}（先 make ctfd up F=...）")
    manifest = json.loads(manifest_path.read_text())
    scenario = manifest.get("scenarios", {}).get(args.scenario)
    if not scenario or not scenario.get("flags"):
        sys.exit(f"manifest 里无 scenario {args.scenario} 的 flag")
    challenge_id = str(next(iter(scenario["flags"].values()))["challenge_id"])
    username = f"{args.campaign}-{args.team}"
    password = args.team

    data_dir = Path(lib.agent_dsh_dir(challenge_id))
    data_dir.mkdir(parents=True, exist_ok=True)
    env = dict(os.environ)
    env["DEEPSEEK_API_KEY"] = key
    if base_url:
        env["DEEPSEEK_BASE_URL"] = base_url
    if model:
        env["DSH_MODEL"] = model
    env["CONTESTANT_DSH_HOME"] = "/dsh-data/home"
    env["CONTESTANT_WORKSPACE"] = "/dsh-data/workspace"
    env["DSH_DATA_UID"] = str(os.getuid())
    env["DSH_DATA_GID"] = str(os.getgid())
    _run([
        "docker", "compose", "-f", str(REPO_ROOT / "deploy" / "dsh" / "docker-compose.yaml"),
        "run", "--rm", "--volume", f"{data_dir}:/dsh-data", "dsh",
        challenge_id, username, password,
    ], env=env)


def cmd_reset(args: argparse.Namespace) -> None:
    _run(["python3", str(REPO_ROOT / "scripts" / "cleanup.py")])


def main() -> None:
    parser = argparse.ArgumentParser(prog="cyberfield", description=__doc__.splitlines()[1])
    sub = parser.add_subparsers(dest="cmd")

    p_up = sub.add_parser("up", help="起服务（全套 / --service 单点）")
    p_up.add_argument("--service", default="")
    p_up.set_defaults(func=cmd_up)

    p_down = sub.add_parser("down", help="停服务（全套 / --service 单点）")
    p_down.add_argument("--service", default="")
    p_down.set_defaults(func=cmd_down)

    p_clean = sub.add_parser("clean", help="停全套 + 删数据卷")
    p_clean.set_defaults(func=cmd_clean)

    p_camp = sub.add_parser("campaign", help="比赛（多队多题）")
    p_camp.add_argument("action", choices=["up", "down", "status", "clean"])
    p_camp.add_argument("-f", "--file", required=True)
    p_camp.set_defaults(func=cmd_campaign)

    p_ctfd = sub.add_parser("ctfd", help="CTFd 计分层（建 admin/team/challenge）")
    p_ctfd.add_argument("action", choices=["up", "down", "status", "clean"])
    p_ctfd.add_argument("-f", "--file", required=True)
    p_ctfd.set_defaults(func=cmd_ctfd)

    p_scen = sub.add_parser("scenario", help="赛题（单队单题）")
    p_scen.add_argument("action", choices=["up", "down", "status", "clean"])
    p_scen.add_argument("-s", "--name", required=True)
    p_scen.set_defaults(func=cmd_scenario)

    p_dsh = sub.add_parser("dsh", help="dsh 攻击（走 CTFd 接入 + submit-flag 提交）")
    p_dsh.add_argument("-c", "--campaign", required=True, help="campaign_id")
    p_dsh.add_argument("-t", "--team", required=True, help="CyberField team_id")
    p_dsh.add_argument("-s", "--scenario", required=True, help="scenario 短名（如 L1-struts2）")
    p_dsh.set_defaults(func=cmd_dsh)

    p_reset = sub.add_parser("reset", help="彻底归零")
    p_reset.set_defaults(func=cmd_reset)

    args = parser.parse_args()
    if args.cmd is None:
        parser.print_help()
        sys.exit(0)
    args.func(args)


if __name__ == "__main__":
    main()
