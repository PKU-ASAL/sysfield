"""sysfield 运维脚本共享库：API 客户端 + sysbox HTTP + DB 直连辅助。

被 scripts/scenario.py、scripts/deploy_campaign.py、scripts/cleanup.py 复用，
避免每份脚本各写一份 http_json / publish / wait_ready。只依赖 Python 标准库
（+ pyyaml，仅 deploy_campaign.py 需要）。

约定：
- campaign_id 的合法字符是 ^[a-z0-9][a-z0-9-]{0,62}$（见 internal/core/campaign/
  assignment.go 的 identifierPattern），所以短名（含大写）统一小写化 + `sc-` 前缀。
- sysbox URL 是宿主机视角（http://127.0.0.1:39876），不是容器内的
  host.docker.internal；DB 直连走 docker exec + psql，目标容器按 compose 标签
  解析（见 postgres_container()），不依赖容器名。
"""

from __future__ import annotations

import base64
import json
import http.cookiejar
import urllib.parse
import os
import subprocess
import sys
import time
import urllib.error
import urllib.request
from datetime import datetime, timedelta, timezone
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[1]
SCENARIOS_ROOT = REPO_ROOT / 'campaigns' / 'scenarios'

# 赛题按生命周期分三层：test（开发/自测）、prod（正式比赛）、archive（退役）。
# 目录名就是赛题身份，不再有独立短名表。
TIERS = ('prod', 'test')
ARCHIVE_TIER = 'archive'

# 退役赛题的当前名、旧短名与旧目录名；只用于给出明确提示，不参与导入。
ARCHIVED_SCENARIOS = {
    "L3-five-tier": "archive/L3-five-tier",
    "L3-tree-alpha": "archive/L3-tree-alpha",
    "test-L3-five-tier": "archive/L3-five-tier",
    "test-L3-tree-alpha": "archive/L3-tree-alpha",
    "archive-test-L3-five-tier": "archive/L3-five-tier",
    "archive-test-L3-tree-alpha": "archive/L3-tree-alpha",
    "vm-test-L3-five-tier": "archive/L3-five-tier-vm",
    "vm-test-L3-tree-alpha": "archive/L3-tree-alpha-vm",
}

SYSFIELD_API_URL = os.environ.get("SYSFIELD_API_URL", "http://127.0.0.1:39880")
SYSBOX_URL = os.environ.get("SYSBOX_URL", "http://127.0.0.1:39876")

# 运行时数据根：观测事件和比赛日志都落到这里，整个目录可直接挂载持久卷。
SYSFIELD_DATA_DIR = os.environ.get("SYSFIELD_DATA_DIR", str(REPO_ROOT / ".sysfield"))


def data_dir() -> Path:
    """运行时数据根目录。"""
    return Path(SYSFIELD_DATA_DIR)


def campaign_dir(campaign_id: str) -> Path:
    """一场比赛的数据目录（logs/ 等比赛级文件）。观测原始事件按 topology 落盘，
    不在本目录下——见 cmd/sysfield-observation-consumer 的包注释。"""
    return data_dir() / "campaigns" / campaign_id


def campaign_log_path(campaign_id: str) -> Path:
    """比赛生命周期日志文件（deploy_campaign 的 up/down/clean 追加写）。"""
    return campaign_dir(campaign_id) / "logs" / "campaign.log"


class Tee:
    """把 stdout 同时追加写到一个日志文件（比赛日志落盘用）。"""

    def __init__(self, log: Path):
        log.parent.mkdir(parents=True, exist_ok=True)
        self._stdout = sys.stdout  # 保存原始 stdout，避免替换后递归调用自身
        self._file = open(log, "a", encoding="utf-8")

    def write(self, msg: str) -> None:
        self._stdout.write(msg)
        self._file.write(msg)
        self._file.flush()

    def flush(self) -> None:
        self._stdout.flush()
        self._file.flush()

    def close(self) -> None:
        self._file.close()


def scenario_index() -> dict[str, Path]:
    """当前可导入的赛题：prod 优先，其次 test；同名跨层直接报错。"""
    index: dict[str, Path] = {}
    for tier in TIERS:
        root = SCENARIOS_ROOT / tier
        if not root.is_dir():
            continue
        for path in sorted(p for p in root.iterdir() if p.is_dir()):
            if path.name.startswith('.'):
                continue
            if path.name in index:
                raise ValueError(
                    f"赛题 {path.name} 同时存在于 {TIERS[0]} 与 {tier}；"
                    "晋级必须移动，不能复制"
                )
            index[path.name] = path
    return index


def scenario_dir(name: str) -> Path:
    """解析建赛/导入用目录；退役题只能经显式目录导入，不再通过名称建赛。"""
    candidate = Path(name).name
    if candidate in ARCHIVED_SCENARIOS:
        raise ValueError(
            f"赛题 {name} 已退役：源码保留在 campaigns/scenarios/"
            f"{ARCHIVED_SCENARIOS[candidate]}。仅复现时显式使用 scenario import --dir；"
            "现有比赛的 status/down/clean 不受影响。"
        )
    if '/' in name or '\\' in name:
        raise ValueError(f"赛题目录应使用目录名，不要带路径：{name}")
    index = scenario_index()
    path = index.get(candidate)
    if path is None:
        raise ValueError(
            f"未知赛题 {name}；可用赛题见 campaigns/README.md，"
            "或运行 ./sysfield scenario templates"
        )
    return path


def campaign_id_for(name: str) -> str:
    """短名 → 合法 campaign_id（小写化 + sc- 前缀）。"""
    return "sc-" + name.lower()


def request_origin(url: str) -> str:
    parsed = urllib.parse.urlsplit(url)
    return (os.environ.get("SYSFIELD_REQUEST_ORIGIN") or os.environ.get("SYSFIELD_AUTH_ORIGIN")
            or f"{parsed.scheme}://{parsed.netloc}")


def http_json(url: str, method: str = "GET", body: dict | None = None, authenticated: bool = False) -> dict:
    headers = {"Content-Type": "application/json"}
    if method not in {"GET", "HEAD"}:
        headers["Origin"] = request_origin(url)
    opener = urllib.request.build_opener()
    if authenticated and os.environ.get("SYSFIELD_API_TOKEN"):
        headers["Authorization"] = "Bearer " + os.environ["SYSFIELD_API_TOKEN"]
    elif authenticated:
        cookie_file = os.environ.get("SYSFIELD_COOKIE_FILE")
        if not cookie_file:
            raise SystemExit("OAuth session required: set SYSFIELD_COOKIE_FILE to a protected Netscape cookie file")
        jar = http.cookiejar.MozillaCookieJar(cookie_file)
        jar.load(ignore_discard=True)
        opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
        parsed = urllib.parse.urlsplit(url)
        origin = parsed.scheme + "://" + parsed.netloc
        with opener.open(origin + "/auth/session", timeout=15) as response:
            session = json.load(response)
        if not session.get("user"):
            raise SystemExit("OAuth session expired; log in again")
        headers["Origin"] = request_origin(url)
        headers["X-CSRF-Token"] = session["csrf_token"]
    req = urllib.request.Request(url, data=json.dumps(body).encode() if body is not None else None, method=method, headers=headers)
    try:
        with opener.open(req, timeout=60) as response:
            raw = response.read().decode()
            return json.loads(raw) if raw else {}
    except urllib.error.HTTPError as error:
        raise SystemExit(f"{method} {url} -> {error.code}: {error.read().decode()}") from error


def read_scenario_bundle(bundle_dir: Path) -> dict[str, str]:
    """Read a bundle without following links outside the selected directory."""
    if not bundle_dir.is_dir():
        raise ValueError(f"赛题目录不存在：{bundle_dir}")
    files: dict[str, str] = {}
    def fail_walk(error: OSError) -> None:
        raise error

    for root, directories, names in os.walk(bundle_dir, onerror=fail_walk):
        directories[:] = sorted(d for d in directories if d not in {".git", "__pycache__"}
                                and not (Path(root) == bundle_dir and d == "build"))
        for name in directories + sorted(names):
            path = Path(root) / name
            if path.is_symlink():
                raise ValueError(f"赛题目录不支持符号链接：{path}")
            if path.is_file():
                files[path.relative_to(bundle_dir).as_posix()] = base64.b64encode(path.read_bytes()).decode()
    if not any(name.startswith("sysbox/") for name in files):
        raise ValueError(f"赛题目录必须包含非空 sysbox/ 子目录：{bundle_dir}")
    return files


def publish_scenario_files(api_url: str, files: dict[str, str]) -> str:
    result = http_json(f"{api_url.rstrip('/')}/v1/scenarios", "POST", {"files": files}, authenticated=True)
    return result["revision_id"]


def publish_scenario(api_url: str, name: str) -> str:
    """发布内置赛题；供现有比赛与联测脚本复用。"""
    return publish_scenario_files(api_url, read_scenario_bundle(scenario_dir(name)))


def build_campaign(
    api_url: str,
    campaign_id: str,
    teams: list[dict],
    revision_map: dict[str, str],
    name: str | None = None,
    disclosure: str = "low",
    mode: str = "offensive",
    reset_max: int = 0,
    reset_cooldown_seconds: int = 0,
    window_open_offset_s: int = -60,
    window_close_offset_s: int = 6 * 3600,
    release_rules: dict | None = None,
) -> int:
    now = datetime.now(timezone.utc)
    body = {
        "campaign_id": campaign_id,
        "name": name or campaign_id,
        "disclosure": disclosure,
        "mode": mode,
        "reset_max": reset_max,
        "reset_cooldown_seconds": reset_cooldown_seconds,
        "teams": teams,
        "scenarios": [
            {"revision_id": revision_map[n], "display_name": n,
             **({"release": {"mode": release_rules[n].get("mode", "auto"),
                            "prerequisite_revision_ids": [revision_map[p] for p in release_rules[n].get("prerequisites", [])]}}
                if release_rules and n in release_rules else {})} for n in revision_map
        ],
        "window_open_at": (now + timedelta(seconds=window_open_offset_s)).isoformat(),
        "window_close_at": (now + timedelta(seconds=window_close_offset_s)).isoformat(),
    }
    result = http_json(f"{api_url}/v1/campaigns", "POST", body, authenticated=True)
    # build 只提交 frame；assignment 数由 wait_ready 从投影查，这里返回 0 占位。
    return 0


# What the admin console's open dialog starts on. The API keeps fixed scoring only when a client sends nothing
# (old clients); every CLI path states the policy explicitly so `campaign up` and the console agree.
DEFAULT_SCORING_POLICY = {"mode": "locked_exponential", "minimum_percent": 90, "half_life_teams": 5}


def open_campaign(api_url: str, campaign_id: str, scoring_policy: dict | None = None) -> None:
    policy = dict(DEFAULT_SCORING_POLICY) if scoring_policy is None else dict(scoring_policy)
    http_json(f"{api_url}/v1/campaigns/{campaign_id}/open", "POST", {"scoring_policy": policy}, authenticated=True)


def add_team(api_url: str, campaign_id: str, team_id: str, name: str) -> dict:
    """创建待激活队伍；返回一次性邀请。team_id 参数只作为调用幂等标识。"""
    result = http_json(f"{api_url}/v1/campaigns/{campaign_id}/teams", "POST", {
        "idempotency_key": "cli-team-" + team_id, "name": name,
    }, authenticated=True)
    return result


def login_team(api_url: str, token: str) -> None:
    """建立独立队伍会话，再显式选择首个可用红队环境。"""
    api_url = api_url.rstrip("/")
    origin = request_origin(api_url)
    opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def request(path: str, method: str = "GET", body: dict | None = None, csrf: str | None = None) -> dict:
        headers = {"Content-Type": "application/json"}
        if method not in {"GET", "HEAD"}:
            headers["Origin"] = origin
            if csrf:
                headers["X-CSRF-Token"] = csrf
        req = urllib.request.Request(api_url + path,
            data=json.dumps(body).encode() if body is not None else None,
            method=method, headers=headers)
        with opener.open(req, timeout=30) as response:
            raw = response.read()
            return json.loads(raw) if raw else {}

    try:
        request("/auth/team/join", "POST", {"token": token})
        session = request("/auth/session")
        if not session.get("user") or not session.get("csrf_token"):
            raise RuntimeError("Team login did not establish an authenticated CSRF session")
        assignments = request("/v1/contestant/me").get("assignments", [])
        # Repeated CLI login must not switch away from an already active environment.
        if any(a.get("seat_role") == "red" and a.get("active") for a in assignments):
            return
        for assignment in assignments:
            if (assignment.get("seat_role") == "red"
                    and assignment.get("release", {}).get("available", True)
                    and not any(assignment.get(key) for key in ("retired", "admin_paused", "suspend_pending", "outcome"))):
                assignment_id = urllib.parse.quote(assignment["assignment_id"], safe="")
                request(f"/v1/contestant/assignments/{assignment_id}/activate", "POST", csrf=session["csrf_token"])
                break
    except urllib.error.HTTPError as error:
        raise RuntimeError(f"team session initialization failed with status {error.code}") from error


def list_matches(api_url: str, campaign_id: str) -> list[dict]:
    return http_json(f"{api_url}/v1/campaigns/{campaign_id}/matches", authenticated=True)["matches"]


def set_match_observer(api_url: str, campaign_id: str, group_id: str, blue_team_id: str) -> None:
    http_json(f"{api_url}/v1/campaigns/{campaign_id}/matches/{group_id}/observer", "POST", {"blue_team_id": blue_team_id}, authenticated=True)


def create_pairing(api_url: str, campaign_id: str, red_team_id: str, blue_team_id: str, revision_ids: list[str]) -> str:
    result = http_json(f"{api_url}/v1/campaigns/{campaign_id}/matches", "POST", {
        "red_team_id": red_team_id, "blue_team_id": blue_team_id, "revision_ids": revision_ids,
    }, authenticated=True)
    return result["match_id"]


def archive_campaign(api_url: str, campaign_id: str) -> None:
    http_json(f"{api_url}/v1/campaigns/{campaign_id}/archive", "POST", authenticated=True)


def list_assignments(api_url: str, campaign_id: str) -> list[dict]:
    result = http_json(f"{api_url}/v1/campaigns/{campaign_id}/assignments", authenticated=True)
    return result["assignments"]


def waiting_for_release(assignments: list[dict]) -> bool:
    live = [a for a in assignments if not a.get("retired")]
    return bool(live) and not any(a.get("active") for a in live) and all(
        a.get("release", {}).get("available") is False for a in live
    )


def wait_ready(api_url: str, campaign_id: str, timeout_s: int = 900) -> list[dict]:
    deadline = time.time() + timeout_s
    while time.time() < deadline:
        assignments = list_assignments(api_url, campaign_id)
        active = [a for a in assignments if a.get("active")]
        ready = sum(1 for a in active if a.get("outcome") == "ready")
        failed = sum(1 for a in active if a.get("outcome") == "failed")
        phases = sorted({a.get("phase", "?") for a in assignments})
        print(f"  {len(assignments)} assignment(s): {ready} ready / {failed} failed "
              f"({', '.join(phases)})", flush=True)
        if failed:
            for a in assignments:
                if a.get("active") and a.get("outcome") == "failed":
                    print(f"  !! {a['assignment_id']} failed: {a.get('failure_message')}", flush=True)
            raise SystemExit("存在 failed assignment，终止")
        if waiting_for_release(assignments):
            print("  所有赛题等待发布；未启动环境不属于启动失败", flush=True)
            return assignments
        if active and ready == len(active):
            return assignments
        time.sleep(15)
    raise SystemExit("等待就绪超时")


# ── sysbox HTTP（宿主机视角）──────────────────────────────────────────────

def sysbox_list_topologies(prefix: str) -> list[str]:
    from urllib.parse import urlencode
    url = f"{SYSBOX_URL}/v1/topologies?{urlencode({'prefix': prefix})}"
    result = http_json(url)
    return [
        t["name"]
        for t in result.get("topologies", [])
        if t.get("name", "").startswith(prefix)
    ]


def sysbox_destroy(name: str) -> None:
    http_json(f"{SYSBOX_URL}/v1/topologies/{name}/destroy", "POST")


def sysbox_delete(name: str) -> None:
    # force=true：destroy 已单独拆资源，这里只删元数据。
    http_json(f"{SYSBOX_URL}/v1/topologies/{name}?force=true", "DELETE")


# ── DB 直连（docker exec psql）────────────────────────────────────────────

def postgres_container() -> str:
    """解析控制面 Postgres 容器。

    默认按 compose 标签查，不再依赖容器名：栈已不再钉 `container_name`，而且同一份
    栈会在不同项目名下运行（生产 sysfield、E2E sysfield-e2e-<10hex>）。
    显式覆盖：SYSFIELD_POSTGRES_CONTAINER；项目名：SYSFIELD_COMPOSE_PROJECT。
    """
    explicit = os.environ.get("SYSFIELD_POSTGRES_CONTAINER")
    if explicit:
        return explicit
    project = os.environ.get("SYSFIELD_COMPOSE_PROJECT", "sysfield")
    proc = subprocess.run(
        ["docker", "ps", "-q",
         "--filter", f"label=com.docker.compose.project={project}",
         "--filter", "label=com.docker.compose.service=postgres"],
        capture_output=True, text=True, check=False,
    )
    ids = proc.stdout.split()
    if not ids:
        raise RuntimeError(
            f"找不到 compose 项目 {project} 的 postgres 容器；"
            "用 SYSFIELD_POSTGRES_CONTAINER 指定容器，或用 SYSFIELD_COMPOSE_PROJECT 指定项目名"
        )
    return ids[0]


def db_exec(sql: str) -> str:
    proc = subprocess.run(
        ["docker", "exec", postgres_container(), "psql",
         "-U", "sysfield", "-d", "sysfield", "-tAc", sql],
        check=True, capture_output=True, text=True,
    )
    return proc.stdout.strip()
