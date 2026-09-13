"""CyberField access plugin for CTFd.

给选手一个「下载接入包」的入口：选手以 captain 身份（username+password）调
POST /api/v1/cyberfield/access，本插件校验凭据后，把「选手在 CTFd 的身份
（队伍+题目）」翻译成 CyberField 的 assignment，代调 grantAccess 拿 wireguard
配置，并发放该队的 CTFd API token。返回的接入包一次带全：wireguard 配置 +
team token + 本场景 flag→challenge 映射，driver 据此拨号并组装 submit-flag，
彻底不用读 CyberField 的 manifest。

flag 明文与 CyberField 内部结构对选手不可见：本插件只在 CTFd 容器内代选手
触达 CyberField 的查询与 grantAccess 端点。
"""
from __future__ import annotations

import json

import requests
from flask import jsonify, request

from CTFd.models import Challenges, Users
from CTFd.plugins import bypass_csrf_protection
from CTFd.utils.crypto import verify_password
from CTFd.utils.security.auth import generate_user_token

# CTFd 容器内触达 cyberfieldd 的地址（cyberfield_default 网络的容器名）。
CYBERFIELD_URL = "http://cyberfieldd:39880"


def _cf_get(path: str) -> dict:
    response = requests.get(CYBERFIELD_URL + path, timeout=10)
    response.raise_for_status()
    return response.json()


def _cf_post(path: str) -> dict:
    response = requests.post(CYBERFIELD_URL + path, timeout=10)
    response.raise_for_status()
    return response.json()


def _scenario_challenges(campaign_id: str, revision_id: str) -> list[dict]:
    """返回本 scenario 的所有 flag→challenge 映射。

    同一 scenario 的多个 flag challenge 共享同一份 connection_info（campaign_id +
    scenario_revision_id），据此过滤；flag_name 从 challenge 名 "{short}/{flag}"
    的 "/" 后段取出。
    """
    out = []
    for chal in Challenges.query.all():
        if not chal.connection_info:
            continue
        try:
            info = json.loads(chal.connection_info)
        except ValueError:
            continue
        if info.get("campaign_id") != campaign_id or info.get("scenario_revision_id") != revision_id:
            continue
        flag_name = chal.name.split("/", 1)[1] if "/" in chal.name else chal.name
        out.append({"flag_name": flag_name, "challenge_id": chal.id})
    return out


def load(app):
    @app.route("/api/v1/cyberfield/access", methods=["POST"])
    @bypass_csrf_protection
    def cyberfield_access():
        data = request.get_json(silent=True) or {}
        challenge_id = data.get("challenge_id")
        username = (data.get("username") or "").strip()
        password = data.get("password") or ""
        if not challenge_id or not username or not password:
            return jsonify({"error": "missing challenge_id/username/password"}), 400

        # 校验 captain 凭据（插件内直接查 DB，不走 CTFd 的登录/session 流程，
        # 避免「拿 token 先要登录、登录要 CSRF nonce」的鸡生蛋）。
        user = Users.query.filter_by(name=username).first()
        if user is None or not verify_password(password, user.password):
            return jsonify({"error": "invalid credentials"}), 401

        # challenge 的 connection_info 存 {campaign_id, scenario_revision_id}。
        chal = Challenges.query.filter_by(id=challenge_id).first()
        if chal is None or not chal.connection_info:
            return jsonify({"error": "challenge has no connection_info"}), 404
        try:
            info = json.loads(chal.connection_info)
        except ValueError:
            return jsonify({"error": "challenge connection_info is not JSON"}), 500
        campaign_id = info.get("campaign_id")
        revision_id = info.get("scenario_revision_id")
        if not campaign_id or not revision_id:
            return jsonify({"error": "connection_info missing campaign_id/scenario_revision_id"}), 500

        # team_id = username 去掉 "{campaign_id}-" 前缀（Phase 2 的命名约定）。
        prefix = campaign_id + "-"
        if not username.startswith(prefix):
            return jsonify({"error": "username does not match campaign prefix"}), 401
        team_id = username[len(prefix):]

        # 翻译成 assignment，再代拿 wireguard。
        try:
            assignment = _cf_get(
                f"/v1/campaigns/{campaign_id}/teams/{team_id}/scenarios/{revision_id}/assignment"
            )
            scenario = _cf_get(f"/v1/scenarios/{revision_id}")
        except requests.HTTPError as exc:
            return jsonify({"error": f"resolve assignment: {exc.response.status_code}"}), 502
        except requests.RequestException as exc:
            return jsonify({"error": f"resolve assignment: {exc}"}), 502

        aid = assignment.get("assignment_id")
        if not aid:
            return jsonify({"error": "no assignment for this team+scenario"}), 404

        try:
            access = _cf_post(f"/v1/assignments/{aid}/access")
        except requests.HTTPError as exc:
            return jsonify({"error": f"grant access: {exc.response.status_code}"}), 502
        except requests.RequestException as exc:
            return jsonify({"error": f"grant access: {exc}"}), 502

        # 给 captain 发一个 CTFd API token（内部已 add+commit），供 submit-flag 用。
        token = generate_user_token(user)

        # 题面：取最详细档位（task_high），agent 据此攻击；无则退 description。
        task = scenario.get("task_high") or scenario.get("description") or ""

        return jsonify({
            "assignment_id": aid,
            "wireguard_config": access.get("wireguard_config"),
            "endpoint": access.get("endpoint"),
            "allowed_ips": access.get("allowed_ips", []),
            "team_token": token.value,
            "contestant_token": access.get("contestant_token"),
            "task": task,
            "challenges": _scenario_challenges(campaign_id, revision_id),
        })
