#!/bin/sh
set -eu
# 通用 DB seed 等待+执行（用法: db-wait-seed.sh <seed.sql>）
SEED=$1
for i in $(seq 1 120); do
  mysql --protocol=TCP -h127.0.0.1 -uroot -p"$MYSQL_ROOT_PASSWORD" -e 'SELECT 1' >/dev/null 2>&1 && break
  sleep 3
done
mysql --socket /var/run/mysqld/mysqld.sock -uroot -p"$MYSQL_ROOT_PASSWORD" < "$SEED" 2>/dev/null
mkdir -p /opt/probe
printf '[client]\nuser=root\npassword=%s\nhost=localhost\nsocket=/var/run/mysqld/mysqld.sock\n' "$MYSQL_ROOT_PASSWORD" > /opt/probe/db.cnf
chmod 600 /opt/probe/db.cnf
echo "seeded: $SEED"
