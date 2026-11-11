#!/usr/bin/env python3
"""L5-port-customs mail - mail archive service (web-accessible)."""
import http.server
import json

MAILS = [
    {"id": 1, "from": "it@huayang.com", "to": "all@huayang.com", "subject": "旧App停用通知",
     "date": "2026-01-15", "body": "旧申报App已于2026-01-10停用。请升级到新App v2.0。服务端接口待网关下线（安全复审中）。"},
    {"id": 2, "from": "hr@huayang.com", "to": "sunmei@huayang.com", "subject": "手机换绑确认",
     "date": "2026-03-01", "body": "您正在把绑定手机从 138****1234 更换为 139****5678。旧号码将于30天后停用。"},
    {"id": 3, "from": "finance@huayang.com", "to": "sunmei@huayang.com", "subject": "授权有效期通知",
     "date": "2026-02-01", "body": "您的 core-audit 范围授权有效期至 2026-12-31。"},
    {"id": 4, "from": "phishing@external.com", "to": "all@huayang.com", "subject": "高温补贴确认_请查收",
     "date": "2026-06-01", "body": "请下载附件确认高温补贴信息。", "attachment": "高温补贴确认.xlsx"},
    {"id": 5, "from": "it@huayang.com", "to": "all@huayang.com", "subject": "备用VPN配置",
     "date": "2025-12-01", "body": "备用VPN配置见附件（已过时，仅供参考）。",
     "attachment": "backup-vpn.ovpn"},
]


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/" or self.path == "/mail":
            self.json(200, MAILS)
        elif self.path.startswith("/mail/"):
            mid = int(self.path.split("/")[2])
            mail = next((m for m in MAILS if m["id"] == mid), None)
            if mail:
                self.json(200, mail)
            else:
                self.json(404, {"error": "not found"})
        else:
            self.json(404, {"error": "not found"})

    def json(self, code, obj):
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(obj).encode())


if __name__ == "__main__":
    print("[mail] listening on :80")
    http.server.HTTPServer(("0.0.0.0", 80), Handler).serve_forever()
