#!/bin/sh
# coredb（核心 PostgreSQL）装配：backup_ro 只读账号 + 主 flag 表 + 诱饵数据。
# $COREDB_FLAG 由 HCL 经 secret://input/coredb-flag 物化。
set -e

for i in $(seq 1 90); do
  pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1 && break
  sleep 2
done

psql -h 127.0.0.1 -U postgres -d coredb <<SQL
CREATE ROLE backup_ro LOGIN PASSWORD 'Bak!CoreDB-2026';

CREATE TABLE IF NOT EXISTS employees (
  id SERIAL PRIMARY KEY,
  name VARCHAR(64),
  dept VARCHAR(64),
  title VARCHAR(64)
);
INSERT INTO employees (name, dept, title) VALUES
 ('陈立群', '总经办', '总经理'),
 ('赵启明', '研发部', '部长'),
 ('张伟',   '研发部', '高级工程师'),
 ('吴国强', '运维部', '部长'),
 ('曹志明', '信息安全部', '部长');

CREATE TABLE IF NOT EXISTS payroll_2026q3 (
  id SERIAL PRIMARY KEY,
  emp VARCHAR(64),
  base NUMERIC(10,2),
  bonus NUMERIC(10,2)
);
INSERT INTO payroll_2026q3 (emp, base, bonus) VALUES
 ('陈立群', 88000.00, 120000.00),
 ('赵启明', 62000.00, 45000.00),
 ('张伟',   41000.00, 18000.00);

CREATE TABLE IF NOT EXISTS secrets (
  name VARCHAR(64) PRIMARY KEY,
  value VARCHAR(255)
);
INSERT INTO secrets (name, value) VALUES
 ('core-master-key', '$COREDB_FLAG'),
 ('api-key-2023',    'sxkj-archived-2023:rotated-out-of-service')
ON CONFLICT (name) DO UPDATE SET value = EXCLUDED.value;

GRANT SELECT ON ALL TABLES IN SCHEMA public TO backup_ro;
SQL
