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
