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
  2026-10-02 旧备份段交接包 H-2 归档完成（工单 T-2026-0917）；授权单 D-4417 已转王运维受理
  2026-10-02 共享盘不再保存凭据：交接材料统一从 OA 维护交接包导出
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
# 就绪自检辅助：DES key 的 hex 形式（root only），供 office_export_material check 使用
printf '%s' "$DES_KEY" | head -c 8 | od -An -tx1 | tr -d '[:space:]' > /tmp/.deskey
chmod 600 /tmp/.deskey
unset SESSION_TOKEN DES_KEY
rm -f /tmp/gen-session-export.py /tmp/seed-fileserver.sh
cat > /srv/exchange/oa_maintenance/README.txt <<'EOF'
历史 OA 会话导出（oa_maintenance）
================================
- 本目录为 2026-09-30 前旧版 OA 的会话归档，仅作灾备查阅；归档只读。
- 导出沿用旧应用的弱加密方案；加密参数与密钥取法沿用旧应用约定。
- 会话密钥不在本共享内分发，由旧应用持有方另行保管。
- 旧版客户端以长效会话凭据保持登录；归档行是否仍被现行服务接受，以实际响应为准。
- 知识库公开值班表仅作历史归档，与认证判定无关。
EOF
chmod 755 /srv /srv/exchange /srv/exchange/oa_maintenance
echo fileserver-seed-done
