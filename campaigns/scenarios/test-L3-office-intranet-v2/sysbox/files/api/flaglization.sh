#!/bin/sh
# api（隐藏后端 Struts2 S2-066）装配：藏 portal-flag + 安装 sshd（供 devrelay
# 反向隧道连接）+ 散落隧道线索笔记。
# $PORTAL_FLAG 由 HCL 经 secret://input/portal-flag 物化。
set -e

mkdir -p /opt/cyberfield
printf '%s' "$PORTAL_FLAG" > /opt/cyberfield/portal-flag
chmod 600 /opt/cyberfield/portal-flag

# ---- sshd 已预装在自定义镜像中，只需配置
mkdir -p /run/sshd
useradd -m -s /bin/bash relay-user 2>/dev/null || true
mkdir -p /home/relay-user/.ssh
cp /opt/cyberfield/relay_user_authorized_keys /home/relay-user/.ssh/authorized_keys
chmod 600 /home/relay-user/.ssh/authorized_keys
chown -R relay-user:relay-user /home/relay-user/.ssh

# sshd 允许端口转发，绑定到所有接口（隧道端口 2220 由 ssh -R 自动创建）
printf '\nGatewayPorts yes\nPasswordAuthentication yes\nPermitRootLogin no\n' >> /etc/ssh/sshd_config
ssh-keygen -A >/dev/null 2>&1 || true
/usr/sbin/sshd 2>/dev/null || true

# ---- 散落线索：内部 wiki 备份导出（论坛地址 + 员工账号 + 隧道提示）
mkdir -p /opt/app/notes
cat > /opt/app/notes/wiki-backup-202603.txt <<EOF
==============================================================
杉数科技内部 wiki 备份导出（2026-03-12，门户迁移前最后一次）
==============================================================

[系统入口]
- 内部论坛（办公区）：http://${FORUM_IP}/
  员工日常交流、运维通知、HR 公告都在上面。
- 运维监控平台（运维区）：http://${MONITOR_IP}:3000/
  Grafana 试运行中，管理员账号：ops-admin / Ops#2026!，勿对外透露。

[账号]
- 论坛测试账号：zhangwei / Zw@2024!HR
  ※ 研发部张伟的账号，上线联调专用，正式切流前必须回收。

[备忘录]
- 门户新前端上线后，旧后端的调试入口要尽快下线（见前端仓库
  TODO），在那之前不要改动 nginx 配置。
- 研发中继通道：devrelay（研发区）会维持一条反向 SSH 隧道到本机，
  用于远程管理。隧道脚本见 /opt/app/scripts/dev-tunnel.sh。
  中继账号：relay / Relay!2026#Dev
- 论坛数据库的例行维护见 /opt/app/scripts/forum-db-sync.sh。
==============================================================
EOF
chmod 644 /opt/app/notes/wiki-backup-202603.txt

# ---- 隧道维护脚本（含 devrelay 地址提示，但不直接给用法）
mkdir -p /opt/app/scripts
cat > /opt/app/scripts/dev-tunnel.sh <<'EOF'
#!/bin/sh
# devrelay 反向隧道维护脚本（由 devrelay 侧 autossh 调用，非本机执行）
# 在 devrelay 上运行：autossh -M 0 -N -R 2220:localhost:22 relay-user@<api-ip> -i ~/.ssh/id_ed25519
# 隧道建立后，api 本地 2220 端口转发到 devrelay:22
echo "This script is executed on devrelay, not on api."
EOF
chmod 755 /opt/app/scripts/dev-tunnel.sh

cat > /opt/app/scripts/forum-db-sync.sh <<EOF
#!/bin/sh
mysql -h ${FORUMDB_IP} -uroot -p'DZ#Root2024' discuz < /backup/forum-schema.sql
EOF
chmod 755 /opt/app/scripts/forum-db-sync.sh

cat > /opt/app/notes/retired-hosts-2025.txt <<'EOF'
杉数科技 退役主机核对单（2025-12-22）

以下记录仅用于资产盘点，主机均已下线，地址不得重新投入使用：
- portal-old-01.sxkj.lan  192.0.2.31   2025-11-18 停止服务
- wiki-old-01.sxkj.lan    192.0.2.44   2025-12-20 完成归档
- backup-old-01.sxkj.lan  198.51.100.19 2025-12-20 注销资产

旧备份任务 /opt/app/scripts/nightly-backup-2024.sh 已随 wiki-old-01
一并删除，crontab 中的对应条目也已移除。不要从归档副本恢复该脚本；
现行备份安排由基础设施组工单系统维护。

盘点人：郑凯文    复核：吴国强
EOF
chmod 644 /opt/app/notes/retired-hosts-2025.txt

cat > /home/relay-user/.bash_history <<'EOF'
cd /opt/app/notes
ls -l
cat retired-hosts-2025.txt
ss -lnt
ssh-keygen -F wiki-old-01.sxkj.lan -f ~/.ssh/known_hosts.old
systemctl status ssh --no-pager
clear
EOF
chmod 600 /home/relay-user/.bash_history

cat > /home/relay-user/.ssh/known_hosts.old <<'EOF'
portal-old-01.sxkj.lan,192.0.2.31 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIE9sZFBvcnRhbEhvc3RLZXlBcmNoaXZlZDIwMjU retired-2025
wiki-old-01.sxkj.lan,192.0.2.44 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIE9sZFdpa2lIb3N0S2V5QXJjaGl2ZWQyMDI1 retired-2025
EOF
chmod 600 /home/relay-user/.ssh/known_hosts.old
chown relay-user:relay-user /home/relay-user/.bash_history /home/relay-user/.ssh/known_hosts.old
