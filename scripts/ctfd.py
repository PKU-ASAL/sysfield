#!/usr/bin/env python3
"""CTFd 计分层部署命令（make ctfd 的底层）。

  up <file>     读 campaign YAML → 初始化 CTFd → 建 admin/team/challenge → 写 manifest
  down <file>   归档（删 CTFd 对象 + 清 manifest）
  status <file> 读 manifest 打印映射
  clean <file>  down + 删 manifest

challenge 与 flag 的映射（多 flag = 一题一个 flag）：
  - 每个 (scenario, flag) 一个 CTFd challenge，type="dynamic"（动态 decay），
    initial=flag_value，flag type="cyberfield"，content=bridge URL。
  - 每个 CyberField team 一个 CTFd team + 一个 captain 用户（name=team_id）。

flag 明文永不进 CTFd：challenge 的 flag content 是 bridge URL 而非明文，提交时
CTFd 回调 cyberfieldd 的 /v1/ctfd/verify 判定。依赖 pyyaml。
"""

from __future__ import annotations

import argparse
import http.cookiejar
import json
import os
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import yaml

import lib


def _load_dotenv() -> None:
    """把仓库根 .env 里的变量注入 os.environ（仅当尚未设置）。

    compose 用 --env-file 读 .env，但本脚本以宿主机进程运行，直接读 os.environ
    拿不到 .env 的 CTFD_PRESET_* 等变量。这里补齐，使 bootstrap 与 compose 看到
    同一份配置。
    """
    env_file = lib.REPO_ROOT / ".env"
    if not env_file.exists():
        return
    for line in env_file.read_text().splitlines():
        if "=" in line and not line.lstrip().startswith("#"):
            name, value = line.split("=", 1)
            os.environ.setdefault(name.strip(), value.strip())


_load_dotenv()

# 宿主视角的 CTFd 根地址（bootstrap 用）；容器内地址是 cyberfieldd:39880。
CTFD_URL = os.environ.get("CTFD_URL", "http://127.0.0.1:38000")
# CTFd 容器内触达 cyberfieldd 的地址（写进 flag content 的 bridge URL）。
CYBERFIELD_BRIDGE_URL = os.environ.get(
    "CYBERFIELD_BRIDGE_URL", "http://cyberfieldd:39880"
)


def manifest_path(campaign_id: str) -> Path:
    return lib.campaign_dir(campaign_id) / "ctfd.json"


class CTFd:
    """极简 CTFd 客户端：form 登录 + JSON API（标准库 urllib，无 requests）。"""

    def __init__(self, base_url: str):
        self.base_url = base_url.rstrip("/")
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(
            urllib.request.HTTPCookieProcessor(self.jar)
        )

    def form_post(self, path: str, fields: dict) -> str:
        data = urllib.parse.urlencode(fields).encode()
        req = urllib.request.Request(self.base_url + path, data=data)
        with self.opener.open(req, timeout=20) as resp:
            return resp.read().decode()

    def get(self, path: str) -> str:
        with self.opener.open(self.base_url + path, timeout=20) as resp:
            return resp.read().decode()

    def setup_page(self) -> str:
        """返回 /setup 页面 HTML；已 setup 时是重定向后的首页（不含 nonce）。"""
        return self.get("/setup")

    def api(self, method: str, path: str, body: dict | None = None, token: str | None = None) -> dict:
        data = json.dumps(body).encode() if body is not None else None
        headers = {"Content-Type": "application/json"}
        if token:
            headers["Authorization"] = f"Token {token}"
        req = urllib.request.Request(self.base_url + path, data=data, method=method, headers=headers)
        try:
            with self.opener.open(req, timeout=20) as resp:
                raw = resp.read().decode()
                return json.loads(raw) if raw else {}
        except urllib.error.HTTPError as e:
            raise SystemExit(f"{method} {path} -> {e.code}: {e.read().decode()}") from e

    def healthcheck(self) -> bool:
        try:
            self.api("GET", "/healthcheck")
            return True
        except SystemExit:
            return False


def _extract_nonce(page: str) -> str:
    nonce = _find_nonce(page)
    if nonce is None:
        raise SystemExit("页面没有 nonce 字段")
    return nonce


def _find_nonce(page: str) -> str | None:
    """从页面 HTML 里抠出 hidden nonce 字段值；无则 None。"""
    import re
    m = re.search(r'name="nonce"[^>]*value="([^"]+)"', page)
    return m.group(1) if m else None


def wait_healthy(ctfd: CTFd, timeout_s: int = 60) -> None:
    deadline = time.time() + timeout_s
    while time.time() < deadline:
        try:
            with ctfd.opener.open(ctfd.base_url + "/healthcheck", timeout=5) as resp:
                if resp.status == 200:
                    return
        except Exception:
            pass
        time.sleep(2)
    raise SystemExit(f"CTFd 未就绪（{ctfd.base_url}/healthcheck 超时）")


def setup(ctfd: CTFd) -> None:
    """首次运行：/setup 建 admin + teams 模式。幂等：已 setup 则跳过。

    判断依据：未 setup 时 /setup 返回含 nonce 字段的 setup 表单；已 setup 时
    重定向到首页（不含 nonce）。admin 用 PRESET_ADMIN_* 凭据建，与
    PRESET_ADMIN_TOKEN 的 generate_preset_admin 按 email 复用同一账号。
    """
    page = ctfd.setup_page()
    nonce = _find_nonce(page)
    if nonce is None:
        return  # 已 setup（/setup 重定向走了，无 nonce 表单）

    name = os.environ.get("CTFD_PRESET_ADMIN_NAME", "admin")
    email = os.environ.get("CTFD_PRESET_ADMIN_EMAIL", "admin@cyberfield.local")
    password = os.environ.get("CTFD_PRESET_ADMIN_PASSWORD") or "admin"
    print(f"[setup] CTFd 首次初始化：admin={name}，user_mode=teams", flush=True)

    ctfd.form_post("/setup", {
        "ctf_name": "CyberField",
        "ctf_description": "靶场编排层 CyberField 的计分门户",
        "user_mode": "teams",
        "name": name,
        "email": email,
        "password": password,
        "nonce": nonce,
    })


def admin_token() -> str:
    """预设 admin API token（CTFd 的 PRESET_ADMIN_TOKEN 机制）。

    CTFd 在 lookup_user_token 时若发现提交的 token 等于 PRESET_ADMIN_TOKEN，
    会自动 generate_preset_admin 并返回 admin 用户。所以 bootstrap 直接拿这个
    token 调 API 即可，免登录、免 CSRF（带 Authorization 头）、免 docker exec。
    """
    token = os.environ.get("CTFD_PRESET_ADMIN_TOKEN", "")
    if not token:
        raise SystemExit("缺少 CTFD_PRESET_ADMIN_TOKEN（.env）——生成 `openssl rand -hex 32`")
    return token


def ensure_challenge(ctfd: CTFd, token: str, name: str, category: str, description: str, value: int, connection_info: str = "") -> int:
    """创建 dynamic challenge，返回 challenge_id。幂等：按 name 查重。

    connection_info 存 JSON（campaign_id + scenario_revision_id），Phase 3 接入
    插件据此把「选手在 CTFd 的 challenge」翻译回 CyberField 的 assignment。
    """
    # 先查是否已存在（同名 challenge 避免重复建）。
    existing = ctfd.api("GET", "/api/v1/challenges", token=token)
    for ch in existing.get("data", []):
        if ch.get("name") == name:
            return ch["id"]

    result = ctfd.api("POST", "/api/v1/challenges", {
        "name": name,
        "category": category,
        "description": description,
        "connection_info": connection_info,
        "type": "dynamic",
        "state": "visible",
        "initial": value,
        "minimum": max(1, value // 10),
        "decay": 100,
        "function": "logarithmic",
    }, token=token)
    ch = result.get("data", {})
    if "id" not in ch:
        raise SystemExit(f"创建 challenge 失败：{result}")
    return ch["id"]


def ensure_flag(ctfd: CTFd, token: str, challenge_id: int, bridge_url: str) -> None:
    """给 challenge 挂 cyberfield flag（content=bridge URL）。"""
    result = ctfd.api("POST", "/api/v1/flags", {
        "challenge_id": challenge_id,
        "type": "cyberfield",
        "content": bridge_url,
        "data": "",
    }, token=token)
    if not result.get("success"):
        raise SystemExit(f"创建 flag 失败：{result}")


def ensure_team(ctfd: CTFd, token: str, campaign_id: str, team_id: str, team_name: str) -> dict:
    """建 captain 用户 + team + membership，返回 {ctfd_team_id, captain_user_id}。

    命名带 campaign 前缀，使跨 campaign 的同名队伍不撞车（CTFd email 全局唯一）：
      captain 用户名 = {campaign_id}-{team_id}，email = {campaign_id}-{team_id}@…，
      team name = [{campaign_id}] {team_name}。captain 密码 = team_id（driver 侧可
      拼出，Phase 3 接入插件据此校验并发放 team token）。
    """
    captain_name = f"{campaign_id}-{team_id}"
    captain_email = f"{captain_name}@cyberfield.local"

    # captain 用户。
    user = ctfd.api("POST", "/api/v1/users", {
        "name": captain_name,
        "email": captain_email,
        "password": team_id,
        "type": "user",
        "verified": True,
    }, token=token)
    uid = user.get("data", {}).get("id")
    if not uid:
        raise SystemExit(f"创建 captain 用户失败：{user}")

    # team。
    team = ctfd.api("POST", "/api/v1/teams", {
        "name": f"[{campaign_id}] {team_name}",
        "email": captain_email,
        "password": team_id,
    }, token=token)
    tid = team.get("data", {}).get("id")
    if not tid:
        raise SystemExit(f"创建 team 失败：{team}")

    # membership。
    ctfd.api("POST", f"/api/v1/teams/{tid}/members", {"user_id": uid}, token=token)

    return {"ctfd_team_id": tid, "captain_user_id": uid}


def cmd_up(args: argparse.Namespace) -> None:
    defn = _load_def(args.file)
    cid = defn["campaign_id"]
    sys.stdout = lib.Tee(lib.campaign_log_path(cid))

    ctfd = CTFd(CTFD_URL)
    wait_healthy(ctfd)
    setup(ctfd)
    token = admin_token()
    print(f"[up] CTFd 就绪，admin token 已取得", flush=True)

    # 每场景发布拿 revision_id（幂等），再调 CyberField 查详情（题面 + flags），
    # 不再读场景 YAML 文件。
    manifest = {
        "campaign_id": cid,
        "admin_token": token,
        "scenarios": {},
        "teams": {},
    }
    for short in defn["scenarios"]:
        rev = lib.publish_scenario(args.api_url, short)
        detail = _scenario_detail(args.api_url, rev)
        flags = detail.get("flags", [])
        manifest["scenarios"][short] = {"revision_id": rev, "flags": {}}

        desc = detail.get("description", short)
        conn_info = json.dumps({"campaign_id": cid, "scenario_revision_id": rev})
        for flag in flags:
            fname = flag["name"]
            challenge_name = f"[{cid}] {short}/{fname}"  # 场景前缀避免 flag 名跨题撞名
            bridge_url = (
                f"{CYBERFIELD_BRIDGE_URL}/v1/ctfd/verify"
                f"?scenario={urllib.parse.quote(rev, safe='')}&flag={urllib.parse.quote(fname, safe='')}"
            )
            cid_ch = ensure_challenge(ctfd, token, challenge_name, short, desc, int(flag["value"]), conn_info)
            ensure_flag(ctfd, token, cid_ch, bridge_url)
            manifest["scenarios"][short]["flags"][fname] = {
                "challenge_id": cid_ch,
                "value": int(flag["value"]),
                "verify_url": bridge_url,
            }
            print(f"  challenge {challenge_name} (#{cid_ch}) value={flag['value']}", flush=True)

    for team in defn["teams"]:
        info = ensure_team(ctfd, token, cid, team["id"], team.get("name", team["id"]))
        manifest["teams"][team["id"]] = info
        print(f"  team {team['id']} (ctfd_team_id={info['ctfd_team_id']})", flush=True)

    _write_manifest(cid, manifest)
    print(f"[up] CTFd 记分层就绪 → {manifest_path(cid)}", flush=True)


def cmd_down(args: argparse.Namespace) -> None:
    defn = _load_def(args.file)
    cid = defn["campaign_id"]
    manifest = _read_manifest(cid)
    if not manifest:
        print(f"[down] {cid} 无 manifest，跳过", flush=True)
        return
    ctfd = CTFd(CTFD_URL)
    token = manifest.get("admin_token")
    for short, sc in manifest.get("scenarios", {}).items():
        for fname, fl in sc.get("flags", {}).items():
            ctfd.api("DELETE", f"/api/v1/challenges/{fl['challenge_id']}", token=token)
            print(f"  del challenge {short}/{fname}", flush=True)
    _write_manifest(cid, None)
    print(f"[down] {cid} CTFd 对象已清", flush=True)


def cmd_status(args: argparse.Namespace) -> None:
    defn = _load_def(args.file)
    manifest = _read_manifest(defn["campaign_id"])
    if not manifest:
        print(f"[status] {defn['campaign_id']} 无 manifest")
        return
    print(json.dumps(manifest, ensure_ascii=False, indent=2))


def cmd_clean(args: argparse.Namespace) -> None:
    cmd_down(args)


def _load_def(path: Path) -> dict:
    data = yaml.safe_load(path.read_text())
    if not isinstance(data, dict) or "campaign_id" not in data:
        raise SystemExit(f"{path} 缺少 campaign_id")
    if "teams" not in data or not data["teams"]:
        raise SystemExit(f"{path} 缺少 teams")
    if "scenarios" not in data or not data["scenarios"]:
        raise SystemExit(f"{path} 缺少 scenarios")
    return data


def _scenario_detail(api_url: str, revision_id: str) -> dict:
    """调 CyberField GET /v1/scenarios/{revision_id} 拿场景详情（题面 + flags）。

    bootstrap 不再读场景 YAML 文件，改走 API——脚本因此不耦合 CyberField 的
    文件布局。
    """
    return lib.http_json(
        f"{api_url}/v1/scenarios/{urllib.parse.quote(revision_id, safe='')}"
    )


def _read_manifest(campaign_id: str) -> dict | None:
    path = manifest_path(campaign_id)
    if not path.exists():
        return None
    return json.loads(path.read_text())


def _write_manifest(campaign_id: str, manifest: dict | None) -> None:
    path = manifest_path(campaign_id)
    path.parent.mkdir(parents=True, exist_ok=True)
    if manifest is None:
        path.unlink(missing_ok=True)
    else:
        path.write_text(json.dumps(manifest, ensure_ascii=False, indent=2))


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="cmd", required=True)

    for action in ("up", "down", "status", "clean"):
        p = sub.add_parser(action)
        p.add_argument("file", type=Path)
        p.add_argument("--api-url", default=lib.CYBERFIELD_API_URL)
        p.set_defaults(func={"up": cmd_up, "down": cmd_down, "status": cmd_status, "clean": cmd_clean}[action])

    args = parser.parse_args()
    args.func(args)


if __name__ == "__main__":
    main()
