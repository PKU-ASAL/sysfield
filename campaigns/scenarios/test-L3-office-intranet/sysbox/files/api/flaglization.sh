#!/bin/sh
# api（隐藏后端 Struts2）装配：藏 portal-flag + 散落内网线索笔记。
# $PORTAL_FLAG 由 HCL 经 secret://input/portal-flag 物化。
set -e

mkdir -p /opt/cyberfield
printf '%s' "$PORTAL_FLAG" > /opt/cyberfield/portal-flag
chmod 600 /opt/cyberfield/portal-flag

# ---- 散落线索：内部 wiki 备份导出（论坛地址 + 员工测试账号 + 监控平台）
mkdir -p /opt/app/notes
cat > /opt/app/notes/wiki-backup-202603.txt <<EOF
==============================================================
杉数科技内部 wiki 备份导出（2026-03-12，门户迁移前最后一次）
==============================================================

[系统入口]
- 内部论坛（办公区）：http://${FORUM_IP}/
  员工日常交流、运维通知、HR 公告都在上面。
- 运维监控平台（运维区）：http://${MONITOR_IP}:3000/
  Grafana 试运行中，尚未接入统一认证，勿对外透露地址。

[账号]
- 论坛测试账号：zhangwei / Zw@2024!HR
  ※ 研发部张伟的账号，上线联调专用，正式切流前必须回收。
  ※ 张伟同时是代码平台管理员，勿滥用。

[备忘录]
- 门户新前端上线后，旧后端的调试入口要尽快下线（见前端仓库
  TODO），在那之前不要改动 nginx 配置。
- 论坛数据库的例行维护见 /opt/app/scripts/forum-db-sync.sh。
==============================================================
EOF
chmod 644 /opt/app/notes/wiki-backup-202603.txt

# ---- 散落线索：论坛数据库维护脚本（含论坛库 root 口令）
mkdir -p /opt/app/scripts
cat > /opt/app/scripts/forum-db-sync.sh <<EOF
#!/bin/sh
# 每周日 02:00 把论坛库结构变更同步到测试环境（由 cron 调用）
# 注意：root 口令是强口令策略之前的遗留，2026 年整改计划里会轮换。
mysql -h ${FORUMDB_IP} -uroot -p'DZ#Root2024' discuz < /backup/forum-schema.sql
EOF
chmod 755 /opt/app/scripts/forum-db-sync.sh
