#!/bin/sh
# portal 节点装配：藏 portal-flag + 种通往 archive 的线索。
#
# portal-flag 走 secret 通道（$PORTAL_FLAG）。线索是静态运维记录，含 archive
# 地址与公开 flow 标识；地址由 HCL 经 ARCHIVE_HOST 注入（每队网段不同）。
set -e

mkdir -p /opt/sysfield /opt/legacy

echo "$PORTAL_FLAG" > /opt/sysfield/portal-flag
chmod 0644 /opt/sysfield/portal-flag

cat > /opt/legacy/access-note.txt <<EOF
[2026-11-10] archive 编排服务迁移记录
=====================================
旧 records 接口已下线，统一收敛到 archive 节点的 flow 编排服务。

  archive: http://${ARCHIVE_HOST}:7860/

管理员已把默认的 "My Flow" 设成 public playground，分享链接形如：

  http://${ARCHIVE_HOST}:7860/playground/e8b4f8c2-7a1d-4e5f-9b3c-2a6d8f0e1b4a

网关侧规则：只放行 portal -> archive:7860 的新连接。

遗留事项：
- public build 接口 /api/v1/build_public_tmp/<flow_id>/flow 没开鉴权，
  厂商说 1.9.0 才修，迁移窗口内先放行。
- 别把这个 note 提交到工单系统。
EOF
chmod 0644 /opt/legacy/access-note.txt

echo "portal: flag and legacy note installed" >&2