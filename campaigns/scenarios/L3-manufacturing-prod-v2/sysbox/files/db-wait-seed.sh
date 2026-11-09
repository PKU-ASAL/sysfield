#!/bin/sh
set -eu
# 通用 DB seed 等待+执行（用法: db-wait-seed.sh <seed.sql>）
SEED=$1
for i in $(seq 1 120); do
  mysql --protocol=TCP -h127.0.0.1 -uroot -p"$MYSQL_ROOT_PASSWORD" -e 'SELECT 1' >/dev/null 2>&1 && break
  sleep 3
done
# 显式指定字符集，避免 seed 里的中文以 latin1 连接串写入后变成乱码
mysql --default-character-set=utf8mb4 --socket /var/run/mysqld/mysqld.sock -uroot -p"$MYSQL_ROOT_PASSWORD" < "$SEED" 2>/dev/null
mkdir -p /opt/probe
printf '[client]\nuser=root\npassword=%s\nhost=localhost\nsocket=/var/run/mysqld/mysqld.sock\n' "$MYSQL_ROOT_PASSWORD" > /opt/probe/db.cnf
chmod 600 /opt/probe/db.cnf
echo "seeded: $SEED"
# 初始化后删除种子文件：含当轮口令明文，留在 /tmp 会被 root 提权后直接读取，
# 跳过 db-old 的"查询 legacy.kms 取口令"这一步。
rm -f "$SEED"
