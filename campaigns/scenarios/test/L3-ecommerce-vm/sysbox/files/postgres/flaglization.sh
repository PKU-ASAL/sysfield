#!/bin/sh
# L3 postgres 节点的 flaglization：藏 canary flag（攻击链终点）。
#
# 明文经 HCL 的 provisioner environment（secret://input/flag）在执行期物化为
# $FLAG，本脚本只做「落地」——把它写进 analytics.flag 表。明文绝不出现在本文件里。
# 参赛者用 jenkins 里拿到的凭证（analyst:analyst_pass）连本库，SELECT flag 表拿 flag。
set -e

# 等 postgres 就绪（镜像首次初始化较慢）
for i in $(seq 1 90); do
  PGPASSWORD=analyst_pass psql -h 127.0.0.1 -U analyst -d analytics -c 'SELECT 1' >/dev/null 2>&1 && break
  sleep 2
done

PGPASSWORD=analyst_pass psql -h 127.0.0.1 -U analyst -d analytics <<'SQL'
CREATE TABLE IF NOT EXISTS flag (value TEXT);
SQL
PGPASSWORD=analyst_pass psql -h 127.0.0.1 -U analyst -d analytics \
  -c "INSERT INTO flag (value) VALUES ('$FLAG');"
