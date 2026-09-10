"""CyberField flag type for CTFd.

CTFd 的开源版只有 static / regex 两种 flag type（HTTP flag type 是 Hosted /
Enterprise 专属）。这个极简插件补上「外部判定」：flag 的 content 存 bridge URL，
compare 把选手提交的 flag POST 到那个 URL，桥接端点复用 CyberField 的
verify-flag 判定逻辑，只回 {"success": bool}。

flag 明文永不进 CTFd 静态配置——content 是 URL 而非 flag 值，明文只在提交时
经桥接端点往返一次、HMAC 判定后丢弃。
"""
from __future__ import annotations

import requests

from CTFd.plugins.flags import BaseFlag, FLAG_CLASSES


class CyberfieldFlag(BaseFlag):
    name = "cyberfield"
    templates = {
        "create": "/plugins/cyberfield_flag/assets/create.html",
        "update": "/plugins/cyberfield_flag/assets/update.html",
    }

    @staticmethod
    def compare(chal_key_obj, provided):
        # content 是 bootstrap 生成的桥接 URL（含 ?scenario=&flag= 查询参数）。
        url = chal_key_obj.content
        try:
            response = requests.post(
                url, json={"flag": provided}, timeout=10
            )
            response.raise_for_status()
            return bool(response.json().get("success"))
        except (requests.RequestException, ValueError):
            # 网络/解析失败一律判「不正确」，绝不误判为正确。
            return False


def load(app):
    FLAG_CLASSES["cyberfield"] = CyberfieldFlag
