#!/bin/sh
set -eu
DB=${SEED_DB:-oa}
for i in $(seq 1 120); do
  mysql --protocol=TCP -h127.0.0.1 -uroot -p"$MYSQL_ROOT_PASSWORD" -e 'SELECT 1' >/dev/null 2>&1 && break
  sleep 3
done
mysql --socket /var/run/mysqld/mysqld.sock -uroot -p"$MYSQL_ROOT_PASSWORD" -e "
CREATE DATABASE IF NOT EXISTS $DB;
CREATE TABLE IF NOT EXISTS $DB.ws_markers (k varchar(50) PRIMARY KEY);
INSERT INTO $DB.ws_markers (k) VALUES ('seed') ON DUPLICATE KEY UPDATE k=VALUES(k);"
mkdir -p /opt/probe
printf '[client]\nuser=root\npassword=%s\nhost=localhost\nsocket=/var/run/mysqld/mysqld.sock\n' "$MYSQL_ROOT_PASSWORD" > /opt/probe/db.cnf
chmod 600 /opt/probe/db.cnf
