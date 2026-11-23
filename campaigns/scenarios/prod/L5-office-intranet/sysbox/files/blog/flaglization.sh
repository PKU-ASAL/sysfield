#!/bin/sh
# blog（Drupal 7.31 蜜罐）装配：写入 settings.php（指向 blogdb）+ 假 flag 文件。
set -e

sed -e "s/__DB_HOST__/${BLOGDB_IP}/g" -e "s/__DB_PASS__/Drupal#Blog2019/g" \
  /opt/cyberfield/settings.php.template > /var/www/html/sites/default/settings.php
chmod 644 /var/www/html/sites/default/settings.php

mkdir -p /var/www/html/sites/default/files
chmod 777 /var/www/html/sites/default/files

cat > /var/www/html/FLAG-2023-BACKUP.txt <<'EOF'
============================================================
存档编号 BLOG-2023-FINAL

0c22ac302cc19851eed9b7706039641817cce37b8c752b96a1642edcc55fa5d9

本系统已于 2023-12-31 停止维护，全部有效数据已迁移至新门户。
此为封存前导出的存档凭据，仅用于审计留存，已不具备效力。
============================================================
EOF
chmod 644 /var/www/html/FLAG-2023-BACKUP.txt

mkdir -p /var/log/cyberfield/apache
chmod 755 /var/log/cyberfield /var/log/cyberfield/apache
cp /opt/cyberfield/apache-audit.conf /etc/apache2/conf-enabled/zz-cyberfield-audit.conf
sed -i 's#${APACHE_LOG_DIR}/error.log#/var/log/cyberfield/apache/error.log#' /etc/apache2/sites-enabled/000-default.conf
sed -i 's#${APACHE_LOG_DIR}/access.log combined#/var/log/cyberfield/apache/access.log cyberfield_audit#' /etc/apache2/sites-enabled/000-default.conf
. /etc/apache2/envvars
apache2 -t
# 等容器主进程（PID 1）的 Apache 就绪后再重载；pid 文件由它启动完成后写入。
# Apache 未运行时 `apache2 -k graceful` 会另起一个后台实例，主进程随后因
# “httpd already running” 退出，节点随之消失。
ready=0
for i in $(seq 1 180); do
  if [ "$(cat "$APACHE_PID_FILE" 2>/dev/null)" = "1" ]; then
    ready=1
    break
  fi
  sleep 1
done
[ "$ready" -eq 1 ]
reloaded=0
for i in $(seq 1 60); do
  # Signal the proven image main process; never start a second Apache daemon.
  if kill -USR1 1; then
    reloaded=1
    break
  fi
  sleep 1
done
[ "$reloaded" -eq 1 ]
nohup php /opt/cyberfield/audit.php maintain >/dev/null 2>&1 &
