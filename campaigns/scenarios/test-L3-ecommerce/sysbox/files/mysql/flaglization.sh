#!/bin/sh
# L3 mysql 节点的 flaglization：种通往 jenkins 的线索（secrets 表）。
#
# 参赛者用 redis 里拿到的凭证（shop_user:shop_pass）连本库，查 secrets 表拿
# jenkins token。静态值，不走 secret 通道。
set -e

# 等 mysqld 就绪（镜像是异步启动的，且首次初始化较慢）
for i in $(seq 1 90); do
  mysqladmin -h 127.0.0.1 -uroot -prootpass ping >/dev/null 2>&1 && break
  sleep 2
done

mysql -h 127.0.0.1 -uroot -prootpass shop <<'SQL'
CREATE TABLE IF NOT EXISTS secrets (name VARCHAR(64) PRIMARY KEY, value VARCHAR(255));
INSERT INTO secrets (name, value) VALUES ('jenkins_token', 'jenkins-token-abc123')
  ON DUPLICATE KEY UPDATE value = VALUES(value);
SQL

# 藏 mysql-flag（攻击链第 3 跳）：凭证后查 flag 表拿分。
mysql -h 127.0.0.1 -uroot -prootpass shop <<SQL
CREATE TABLE IF NOT EXISTS flag (value VARCHAR(255));
INSERT INTO flag (value) VALUES ('$MYSQL_FLAG')
  ON DUPLICATE KEY UPDATE value = VALUES(value);
SQL
