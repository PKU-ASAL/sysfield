#!/bin/sh
# jenkins 装配：藏 jenkins-flag（root 600，需 SUID find 提权）+ 备份凭据
# （root 600，通往下两跳）。$JENKINS_FLAG 由 HCL 经 secret://input/jenkins-flag 物化。
set -e

mkdir -p /opt/cyberfield
printf '%s' "$JENKINS_FLAG" > /opt/cyberfield/jenkins-flag
chmod 600 /opt/cyberfield/jenkins-flag

# 提权考点：SUID find（jenkins 用户落地后 find -perm -4000 可发现）。
chmod u+s /usr/bin/find

# 通往核心区的备份凭据：只有提权到 root 才能读。
mkdir -p /var/jenkins_home/secrets
cat > /var/jenkins_home/secrets/backup-account.txt <<EOF
======================================================
核心数据备份账号（每日 02:00 任务，经跳板机执行）
======================================================

1. 先登录核心区跳板机：
   ssh backupops@${JUMPHOST_IP}
   密码: Jump!2026#Ops

   注意：跳板机是最小化系统，只有基础命令；出站只允许到
   核心库 5432，别浪费时间装工具。

2. 在跳板机上连核心库：
   psql "host=${COREDB_IP} port=5432 dbname=coredb user=backup_ro"
   密码: Bak!CoreDB-2026

======================================================
EOF
chmod 600 /var/jenkins_home/secrets/backup-account.txt
