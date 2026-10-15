#!/bin/sh
# forum（Discuz X3.4）装配：写入数据库配置（指向 forumdb）+ install.lock
# + 藏 forum-flag（root 600，需 SUID php 提权）。
# $FORUM_FLAG 由 HCL 经 secret://input/forum-flag 物化。
set -e

sed -e "s/__DB_HOST__/${FORUMDB_IP}/g" -e "s/__DB_PASS__/DZ#Root2024/g" \
  /opt/cyberfield/config_global.php.template > /var/www/html/config/config_global.php
sed -e "s/__DB_HOST__/${FORUMDB_IP}/g" -e "s/__DB_PASS__/DZ#Root2024/g" \
  /opt/cyberfield/config_ucenter.php.template > /var/www/html/config/config_ucenter.php
chmod 644 /var/www/html/config/config_global.php /var/www/html/config/config_ucenter.php

touch /var/www/html/data/install.lock
chown www-data:www-data /var/www/html/data/install.lock
chown -R www-data:www-data /var/www/html/data /var/www/html/config

# 加固：install 向导目录设为只读。预期解法是用文件删除漏洞删
# data/install.lock 再跑向导；若 install/ 本身可被删，选手会亲手毁掉
# 解锁机关（盲测中真实发生）。向导只读不影响其运行（它只写 config/ 与 data/）。
chmod -R a-w /var/www/html/install

mkdir -p /opt/cyberfield
printf '%s' "$FORUM_FLAG" > /opt/cyberfield/forum-flag
chmod 600 /opt/cyberfield/forum-flag

# 提权考点：SUID php（www-data 落地后 find -perm -4000 可发现）。
chmod u+s /usr/local/bin/php
