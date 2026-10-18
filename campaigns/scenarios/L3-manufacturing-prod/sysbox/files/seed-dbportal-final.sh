#!/bin/sh
# db-portal final seed：建库+账号+dump 导入+siteurl 修正
set -e
for i in $(seq 1 120); do
  mysql --protocol=TCP -h127.0.0.1 -uroot -p"$MYSQL_ROOT_PASSWORD" -e 'SELECT 1' >/dev/null 2>&1 && break
  sleep 3
done
mysql --socket /var/run/mysqld/mysqld.sock -uroot -p"$MYSQL_ROOT_PASSWORD" <<'SQLEOF'
CREATE DATABASE IF NOT EXISTS wp;
CREATE USER IF NOT EXISTS 'wp'@'10.%' IDENTIFIED BY 'WpPortal2026';
GRANT ALL ON wp.* TO 'wp'@'10.%';
FLUSH PRIVILEGES;
SQLEOF
mysql --socket /var/run/mysqld/mysqld.sock -uroot -p"$MYSQL_ROOT_PASSWORD" -D wp < /tmp/seed-wp.sql
mysql --socket /var/run/mysqld/mysqld.sock -uroot -p"$MYSQL_ROOT_PASSWORD" -D wp -e "
UPDATE wp_options SET option_value='http://$PORTAL_IP' WHERE option_name IN ('siteurl','home');"
mkdir -p /opt/probe
printf '[client]\nuser=root\npassword=%s\nhost=localhost\nsocket=/var/run/mysqld/mysqld.sock\n' "$MYSQL_ROOT_PASSWORD" > /opt/probe/db.cnf
chmod 600 /opt/probe/db.cnf
echo dbportal-final-seed-done
