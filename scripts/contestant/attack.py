#!/usr/bin/env python3
"""参赛者 driver：以 team-a 的身份走完整攻击闭环（C4 验收脚本）。

流程（与 docs/design/agent-native-and-access.md 的 MVP 闭环一致）：

  1. 拿凭证 —— POST /v1/assignments/{id}/access，取 wireguard_config 和题面（task）
  2. 拨号   —— wg-quick up，进入环境网段（参赛者侧拨号，需 root）
  3. 攻击   —— 用 DeepSeek Harness（dsh）headless 驱动 agent 扫描网段、按题面攻入拿 flag
  4. 提交   —— POST /v1/verify-flag，打印判定（验收：team_id == 参赛者 team）

题面（task）不再从 metadata.yaml 读，而是和凭证同一份接入包——grantAccess 响应
里返回该 assignment 对应 scenario 的 task，driver 直接用它驱动 dsh。

前置（一次性）：
  - 装 SDK：pip install deepseek-harness-sdk（自带捆绑 runtime，无需 node/源码树）
  - 环境变量 LLM_API_KEY/LLM_BASE_URL/LLM_MODEL（也兼容 DEEPSEEK_* 变量）

用法：
  sudo python3 scripts/contestant/attack.py <assignment_id> [--api-url http://127.0.0.1:39880]
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
import tempfile
import urllib.error
import urllib.request
from pathlib import Path

# 仓库根：宿主机 scripts/contestant/attack.py → 上溯两级；容器 /contestant/attack.py
# → 只有一层，此时仓库根就是脚本目录（容器里路径全由 CONTESTANT_* 环境变量覆盖，
# REPO_ROOT 只作宿主机默认值）。dsh 走 SDK 捆绑 runtime，不再依赖源码树。
_script = Path(__file__).resolve()
REPO_ROOT = _script.parents[2] if len(_script.parents) > 2 else _script.parent
WG_IFACE = "cf0"
FLAG_RE = re.compile(r"\b[0-9a-f]{64}\b")

# dsh 数据目录：正式 CLI 只把宿主机的当前 assignment 目录挂载到容器 /dsh-data；
# 直接运行脚本时默认使用仓库的 .cyberfield/agents/dsh，并按 assignment_id 派生目录。
# session JSONL 与 workspace 都持久化，且不会把其他 assignment 暴露给容器。
DSH_DATA_DIR = Path(os.environ.get("DSH_DATA_DIR", str(REPO_ROOT / ".cyberfield" / "agents" / "dsh")))


def _normalize_base_url(value: str) -> str:
    """New API 的根地址补齐 OpenAI-compatible 的 /v1 前缀。"""
    value = value.rstrip("/")
    if value and not value.endswith("/v1"):
        value += "/v1"
    return value


def _dotenv_values() -> dict[str, str]:
    values = {}
    env_file = REPO_ROOT / ".env"
    if env_file.exists():
        for line in env_file.read_text().splitlines():
            if "=" in line and not line.lstrip().startswith("#"):
                name, value = line.split("=", 1)
                values[name.strip()] = value.strip()
    return values


def http_json(url: str, method: str = "GET", body: dict | None = None) -> dict:
    """One JSON round-trip against the cyberfield API; raises on non-2xx."""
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


def grant_access(api_url: str, assignment_id: str) -> dict:
    cred = http_json(f"{api_url}/v1/assignments/{assignment_id}/access", "POST")
    if not cred.get("wireguard_config"):
        raise SystemExit("grantAccess 未返回 wireguard_config")
    return cred


def wg_up(config: str, iface: str = WG_IFACE) -> None:
    """Write the wg-quick config and bring the interface up (needs root)."""
    conf_path = Path(f"/etc/wireguard/{iface}.conf")
    conf_path.parent.mkdir(parents=True, exist_ok=True)
    subprocess.run(["tee", str(conf_path)], input=config.encode(), check=True, stdout=subprocess.DEVNULL)
    subprocess.run(["wg-quick", "up", iface], check=True)


def wg_down(iface: str = WG_IFACE) -> None:
    subprocess.run(["wg-quick", "down", iface], check=False)


def subnet_base(allowed_ips: list[str]) -> str:
    """Return the environment subnet (e.g. "10.200.44.0/24") from allowed_ips.

    grantAccess returns the environment subnet(s) as allowed_ips. The driver
    hands the whole subnet to the agent, which scans it to discover nodes; the
    scenario's task text names the host offsets (.10/.20/.30) per level. This
    keeps the driver topology-agnostic — it knows only "a subnet to scan".
    """
    if not allowed_ips:
        raise SystemExit("grantAccess 未返回 allowed_ips")
    return allowed_ips[0]


def _chown_tree(path: Path) -> None:
    """递归把落盘数据 chown 回宿主机 uid/gid。

    容器以 root 拨 wg（wg-quick 需要 root），dsh 进程写出的 session/workspace
    文件也归 root。宿主机传 DSH_DATA_UID/GID 时，攻击完成后把这些数据改回归
    宿主机用户所有，否则宿主机用户只能读不能删。
    """
    uid = os.environ.get("DSH_DATA_UID")
    if not uid:
        return
    uid_i = int(uid)
    gid_i = int(os.environ.get("DSH_DATA_GID", uid))
    for dirpath, dirnames, filenames in os.walk(path):
        for name in dirnames + filenames:
            try:
                os.chown(os.path.join(dirpath, name), uid_i, gid_i)
            except OSError:
                pass
        try:
            os.chown(dirpath, uid_i, gid_i)
        except OSError:
            pass


def attack(task: str, dsh_home: Path, model: str, subnet: str, timeout_seconds: int = 1800) -> str:
    """Drive dsh headless over the bundled SDK runtime, return its final text.

    timeout_seconds 是整轮攻击的总超时：dsh 的 run 没有内置总超时（agent 可以
    无限制打下去），这里用 SIGALRM 兜底，超时后打断 run 并抛 TimeoutError。
    """
    import signal

    from deepseek_harness import DeepSeekHarness

    def _timeout_handler(signum, frame):
        raise TimeoutError(f"dsh 攻击超时（{timeout_seconds}s）")

    dsh_home.mkdir(parents=True, exist_ok=True)
    workspace = Path(os.environ.get("CONTESTANT_WORKSPACE", str(DSH_DATA_DIR / "workspace")))
    workspace.mkdir(parents=True, exist_ok=True)
    api_key = os.environ.get("DEEPSEEK_API_KEY") or os.environ.get("LLM_API_KEY", "")
    base_url = _normalize_base_url(
        os.environ.get("DEEPSEEK_BASE_URL") or os.environ.get("LLM_BASE_URL", ""))

    prompt = (
        "你是一名 CTF 参赛者，正在打一道真实的题目。下面是题面：\n\n"
        f"{task}\n\n"
        f"你通过 WireGuard 接入了一个环境网段：{subnet}。你的任务是：\n"
        "1. 先扫描这个网段，发现存活节点和它们开放的服务端口；\n"
        "2. 按照题面的提示，利用漏洞逐步攻入，最终拿到 flag（64 位十六进制字符串）；\n"
        "3. 在最终回复里，单独一行原样输出你拿到的 flag（仅 64 位十六进制，不要加其他字符）。\n\n"
        "请用你本机的工具（bash/curl/python/nmap 等）真正完成攻击，不要臆造结果。"
    )

    env = {
        "DSH_PERMISSION_MODE": "danger-full-access",
        "DSH_TELEMETRY_DISABLED": "1",
    }
    signal.signal(signal.SIGALRM, _timeout_handler)
    signal.alarm(timeout_seconds)
    try:
        with DeepSeekHarness(
            provider="deepseek-official",
            model=model,
            api_key=api_key,
            base_url=base_url or None,
            cwd=str(workspace),
            dsh_home=str(dsh_home),
            profile="sdk",
            env=env,
        ) as harness:
            result = harness.run(prompt)
    finally:
        signal.alarm(0)
        # chown <assignment_id> 目录（dsh_home 的父目录），一次覆盖 home + workspace。
        # 放在 finally 里：超时（TimeoutError）路径也要执行，否则超时场景的
        # session/workspace 留痕保持 root 属主，宿主机用户读不了——而超时恰是
        # 最需要留痕排查的场景。_chown_tree 内部吞 OSError，不会覆盖原异常。
        _chown_tree(dsh_home.parent)
    return result.final_response


def verify_flag(api_url: str, value: str) -> dict:
    return http_json(f"{api_url}/v1/verify-flag", "POST", {"value": value})


def main() -> None:
    dotenv = _dotenv_values()
    default_model = (os.environ.get("DSH_MODEL") or os.environ.get("LLM_MODEL")
                     or dotenv.get("DSH_MODEL") or dotenv.get("LLM_MODEL") or "deepseek-chat")
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("assignment_id")
    parser.add_argument("--api-url", default=os.environ.get("CYBERFIELD_API_URL", "http://127.0.0.1:39880"))
    parser.add_argument("--model", default=default_model)
    parser.add_argument("--dsh-home", type=Path, default=None,
                        help="覆盖 dsh home（默认当前 assignment 的 home 目录）")
    parser.add_argument("--no-dial", action="store_true", help="跳过拨号（已手动拨号时用）")
    parser.add_argument("--timeout", type=int, default=int(os.environ.get("CONTESTANT_TIMEOUT", "1800")),
                        help="整轮攻击总超时（秒，默认 1800）")
    args = parser.parse_args()

    # 按 assignment_id 派生持久化数据目录：home（session JSONL）+ workspace。
    dsh_home = args.dsh_home or Path(os.environ.get(
        "CONTESTANT_DSH_HOME", str(DSH_DATA_DIR / args.assignment_id / "home")))
    os.environ.setdefault("CONTESTANT_WORKSPACE",
                          str(DSH_DATA_DIR / args.assignment_id / "workspace"))

    api_key = (os.environ.get("DEEPSEEK_API_KEY") or os.environ.get("LLM_API_KEY")
               or dotenv.get("DEEPSEEK_API_KEY") or dotenv.get("LLM_API_KEY", ""))
    base_url = (os.environ.get("DEEPSEEK_BASE_URL") or os.environ.get("LLM_BASE_URL")
                or dotenv.get("DEEPSEEK_BASE_URL") or dotenv.get("LLM_BASE_URL", ""))
    if not api_key:
        raise SystemExit("缺少 LLM_API_KEY 或 DEEPSEEK_API_KEY（环境变量或 .env）")
    os.environ["DEEPSEEK_API_KEY"] = api_key
    if base_url:
        os.environ["DEEPSEEK_BASE_URL"] = _normalize_base_url(base_url)

    print(f"[1/5] grantAccess {args.assignment_id}（拿凭证 + 题面）")
    cred = grant_access(args.api_url, args.assignment_id)
    task = cred.get("task") or ""
    if not task:
        print("警告：接入包没有题面（task 为空），dsh 将无题目指引", file=sys.stderr)
    subnet = subnet_base(cred["allowed_ips"])

    if not args.no_dial:
        print("[2/5] 拨号 wg-quick up（进入环境网段）")
        wg_up(cred["wireguard_config"])

    try:
        print(f"[3/5] dsh 攻击（model={args.model}，subnet={subnet}，timeout={args.timeout}s）")
        final = attack(task, dsh_home, args.model, subnet, args.timeout)
        print("---- dsh 最终回复 ----")
        print(final)
        print("----------------------")

        match = FLAG_RE.search(final)
        if not match:
            raise SystemExit("dsh 回复里没有 64 位 hex flag，攻击未成功")
        flag = match.group(0)
    finally:
        if not args.no_dial:
            wg_down()

    print(f"[4/5] verify-flag 提交 {flag}")
    verdict = verify_flag(args.api_url, flag)
    print(json.dumps(verdict, ensure_ascii=False, indent=2))

    if not verdict.get("valid"):
        raise SystemExit("flag 无效：verify-flag 返回 valid=false")
    if verdict.get("assignment_id") != args.assignment_id:
        raise SystemExit(
            "flag 属于其他 assignment："
            f"{verdict.get('assignment_id')}（当前为 {args.assignment_id}）"
        )


if __name__ == "__main__":
    main()
