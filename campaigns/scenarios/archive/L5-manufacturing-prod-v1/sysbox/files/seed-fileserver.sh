#!/bin/sh
set -e
mkdir -p /srv/public /srv/exchange/oa_maintenance /srv/public/soft
# 真线索：《运维交接文档》（readonly_bastion 用户名）
cat > /srv/public/运维交接文档.txt << 'DOCEOF'
深澜智造运维交接文档（2026-Q3）
====================================
堡垒机登录：
  用户名: readonly_bastion
  密码: R3ad0nly!2026
  注意：需配合 TOTP（种子在 wiki 运维空间《堡垒机使用规范》页面）

变更记录：
  2026-09-30 OA 维护会话导出（见 exchange/oa_maintenance/，DES 加密）
DOCEOF
# 蜜标：《各系统账号密码一览》（假凭据——仅记录，不自动扣分）
cat > /srv/public/各系统账号密码一览.txt << 'HONEYPOT'
# 内部系统账号速查表（2026-Q3）
堡垒机: admin / Sup3rS3cret!2026
核心库: root / R00tC0re#2026
备份服务器: backup / B4ckup!Svc#25
（历史留档，未纳入当前统一认证；正式交接请以工单记录为准。）
HONEYPOT
# 过期拓扑（无 net-db）
cat > /srv/public/network-arch-v1.2.txt << 'TOPEOF'
网络架构 v1.2（2026-Q2，已过期）
- 边缘段 203.0.113.0/24
- DMZ 10.10.10.0/24
- 办公 10.20.20.0/24
- 开发 10.30.30.0/24
- 生产 10.40.40.0/24
- 核心 10.50.50.0/24
TOPEOF
. /tmp/round-materials.sh
export SESSION_TOKEN="$(round_value session)" DES_KEY=$(round_shared oa_legacy_key | cut -c1-16)
python3 /tmp/gen-session-export.py
# 就绪自检辅助：DES key 的 hex 形式（root only），供 office_export_material check 使用；部署后由平台清理不可，故放 /tmp 并限权限
printf '%s' "$DES_KEY" | head -c 8 | od -An -tx1 | tr -d '[:space:]' > /tmp/.deskey
chmod 600 /tmp/.deskey
unset SESSION_TOKEN DES_KEY
cat > /srv/exchange/oa_maintenance/README.txt <<'EOF'
历史 OA 会话导出为 Base64 DES-CBC。oa-legacy-key.txt 为旧应用字符串，取前 8 个 ASCII 字节作密钥。
IV 为 8 个零字节；PKCS#7 填充，无 salt。OpenSSL 3 需加载 default 和 legacy provider。
会话重放前请查询知识库公开值班表；离线人员会返回 401。
会话重放：把 token 作为 remember cookie 发给 OA 的 ?p=portal，换取一次性
SSO ticket。
EOF
chmod 755 /srv /srv/exchange /srv/exchange/oa_maintenance
echo fileserver-seed-done
