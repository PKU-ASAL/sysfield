#!/usr/bin/env python3
"""彻底归零（make reset-all）：清空 cyberfield 全部业务数据 + sysbox 全部 cf-* topology。

顺序（先停 cyberfieldd，避免 reconcile 竞态把已删 topology 重建）：
  1. docker compose stop cyberfieldd
  2. sysbox 逐个 cf-* topology：destroy（拆资源）+ delete（删元数据）
  3. docker 兜底：rm -f 残留 sysbox-lab-cf-* 容器 + rm 残留 sysbox/cf 网络
   4. TRUNCATE 10 张业务表（schema_migrations 保留）
  5. docker compose start cyberfieldd（空库启动）
"""

from __future__ import annotations

import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import lib

COMPOSE = [
    "docker", "compose",
    "--env-file", str(lib.REPO_ROOT / ".env"),
    "-f", str(lib.REPO_ROOT / "deploy" / "cyberfield" / "docker-compose.yaml"),
]


def _clean_sysbox() -> None:
    topologies = lib.sysbox_list_topologies("cf-")
    print(f"[reset] sysbox 侧 {len(topologies)} 个 cf-* topology", flush=True)
    for topo in topologies:
        for fn in (lib.sysbox_destroy, lib.sysbox_delete):
            try:
                fn(topo)
            except SystemExit:
                pass
        print(f"[reset] 删 {topo}", flush=True)


def _clean_docker() -> None:
    # 容器
    proc = subprocess.run(
        ["docker", "ps", "-aq", "--filter", "name=sysbox-lab-cf-"],
        capture_output=True, text=True,
    )
    ids = proc.stdout.split()
    if ids:
        subprocess.run(["docker", "rm", "-f"] + ids, check=False)
        print(f"[reset] 强制删除 {len(ids)} 个残留容器", flush=True)

    # 网络（只清 cyberfield 的 cf-* 网络；sysbox 自己的 sysbox_default /
    # sandbox 网络含 "sysbox" 但不含 "cf-"，须保留）
    proc = subprocess.run(
        ["docker", "network", "ls", "--format", "{{.Name}}"],
        capture_output=True, text=True,
    )
    networks = [n for n in proc.stdout.split() if "cf-" in n]
    for n in networks:
        subprocess.run(["docker", "network", "rm", n], check=False)
    if networks:
        print(f"[reset] 删除 {len(networks)} 个残留网络", flush=True)


def _truncate_db() -> None:
    tables = (
        "campaigns, scenarios, campaign_teams, campaign_scenarios, assignments, "
        "canaries, access_leases, assignment_events, observations, assignment_subnets"
    )
    lib.db_exec(f"TRUNCATE TABLE {tables} RESTART IDENTITY CASCADE")
    print("[reset] 已截断 10 张业务表", flush=True)


def main() -> None:
    subprocess.run(COMPOSE + ["stop", "cyberfieldd"], check=True)
    try:
        _clean_sysbox()
        _clean_docker()
        _truncate_db()
    finally:
        subprocess.run(COMPOSE + ["start", "cyberfieldd"], check=True)
    print("[reset] 完成：环境已归零", flush=True)


if __name__ == "__main__":
    main()
