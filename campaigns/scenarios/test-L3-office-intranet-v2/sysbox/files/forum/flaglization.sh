#!/bin/sh
# forum（Discuz X3.4）装配：写入数据库配置（指向 forumdb）+ install.lock
# + service flag 供 www-data 直读，host flag 仅允许 SUID php 提权后读取。
# 两个输入分别由 HCL 经 secret://input/<objective> 物化。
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
touch /opt/cyberfield/forum-service-flag /opt/cyberfield/forum-host-flag
chown root:www-data /opt/cyberfield/forum-service-flag
chown root:root /opt/cyberfield/forum-host-flag
chmod 640 /opt/cyberfield/forum-service-flag
chmod 600 /opt/cyberfield/forum-host-flag
printf '%s' "$FORUM_SERVICE_FLAG" > /opt/cyberfield/forum-service-flag
printf '%s' "$FORUM_HOST_FLAG" > /opt/cyberfield/forum-host-flag

GITEA_ADMIN_PASS=$(printf 'gitea-admin:%s' "$GITEA_ADMIN_PASS" | sha256sum | cut -d' ' -f1)
cat > /opt/cyberfield/gitea-admin.txt <<EOF
代码平台应急管理员（仅在故障恢复时使用）
平台: http://${GITEA_IP}:3000/
账号: gitops-admin
密码: ${GITEA_ADMIN_PASS}
EOF
chmod 600 /opt/cyberfield/gitea-admin.txt

# 提权考点：SUID php（www-data 落地后 find -perm -4000 可发现）。
chmod u+s /usr/local/bin/php
