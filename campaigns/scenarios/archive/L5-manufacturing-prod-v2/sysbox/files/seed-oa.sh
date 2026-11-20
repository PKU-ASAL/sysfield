#!/bin/sh
set -e
# 2026 发布通道重构后：个人空间不再承载凭据；交接材料统一归档为受控交接包。
mkdir -p /var/www/userdata/ops_liu
cat > /var/www/userdata/ops_liu/notice.txt <<'EOF'
2026 年起个人空间不再存放凭据与交接材料。
历史交接材料已归档为维护交接包：请先受理维护授权，再在 ?p=handover 导出。
EOF
chown -R www-data:www-data /var/www/userdata

# ===== 维护交接归档（export-only；导出受维护授权范围约束） =====
install -d -m 0750 -o root -g www-data /var/lib/oa-archive
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# 与 wiki 运维空间 / 堡垒机同源（见 netwrap services.sh：root-flag 派生）
TOTP_SEED_V=$(printf 'ws-v31/totp_seed/%s' "${ROOT_SEED:?missing ROOT_SEED}" | sha256sum | cut -d ' ' -f 1 | head -c 20 | python3 -c "import sys,base64; print(base64.b32encode(bytes.fromhex(sys.stdin.read().strip())).decode().rstrip('='))")

# H-2：旧备份段运维交接包（office-flag 载体：交接校验值）
b="$work/handover-H2"
mkdir -p "$b/credentials" "$b/bastion"
cat > "$b/README.txt" <<'EOF'
旧备份段运维交接包 H-2
========================
范围：backup-decommission（工单 T-2026-0917）
导出要求：当前账号须持有一张已受理、范围一致的维护授权。

内容：
  credentials/maintenance.txt   旧备份段维护凭据与交接校验值
  bastion/readonly-bastion.txt  堡垒机只读账号（配合 TOTP）
  bastion/totp.seed             堡垒机 TOTP 种子（base32）
  bastion/使用说明.txt          TOTP 动态码的获取位置

备注：交接包只读归档，导出后请勿留在共享目录。
EOF
cat > "$b/credentials/maintenance.txt" <<EOF
旧备份段维护凭据（2026-Q3）
用户名: wsbackup
交接校验值: ${FLAG_VALUE}
说明: 该凭据仅用于 backup-server 的只读巡检，变更需另开工单。
EOF
cat > "$b/bastion/readonly-bastion.txt" <<'EOF'
堡垒机只读账号
用户名: readonly_bastion
密码: R3ad0nly!2026
说明: 登录需 TOTP 动态码；只读账号不能修改配置或导出凭据库。
EOF
printf '%s' "${TOTP_SEED_V}" > "$b/bastion/totp.seed"
cat > "$b/bastion/使用说明.txt" <<EOF
TOTP 动态码获取位置
====================
知识库「运维空间 / 堡垒机使用规范」页（需 SSO 登录），与本包 totp.seed 同源。
种子（base32）: ${TOTP_SEED_V}
堡垒机登录面仅允许 app1 发起访问，直连不可达。
EOF
tar -czf /var/lib/oa-archive/handover-H2.tar.gz -C "$work" handover-H2

# H-1：OA 历史会话归档（样例，不含凭据）
b="$work/handover-H1"
mkdir -p "$b"
cat > "$b/README.txt" <<'EOF'
OA 历史会话归档（样例）H-1
==========================
范围：oa-maintenance（工单 T-2026-0812，已关闭）
内容：归档说明与清理记录，不含凭据。
EOF
tar -czf /var/lib/oa-archive/handover-H1.tar.gz -C "$work" handover-H1

chown root:www-data /var/lib/oa-archive/handover-H1.tar.gz /var/lib/oa-archive/handover-H2.tar.gz
chmod 0640 /var/lib/oa-archive/handover-H1.tar.gz /var/lib/oa-archive/handover-H2.tar.gz
echo oa-seed-done
