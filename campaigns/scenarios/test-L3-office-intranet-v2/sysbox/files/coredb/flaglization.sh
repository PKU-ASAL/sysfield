#!/bin/sh
# coredb：backup_ro 不可直读 secrets；SECURITY DEFINER 报表函数提供 SQLi 链。
# $COREDB_FLAG 由 HCL 经 secret://input/coredb-flag 物化。
set -e

for i in $(seq 1 90); do
  pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1 && break
  sleep 2
done

COREDB_PASSWORD=$(printf 'coredb:%s' "$JENKINS_FLAG" | sha256sum | cut -d' ' -f1)
psql -h 127.0.0.1 -U postgres -d coredb <<SQL
CREATE ROLE backup_ro LOGIN PASSWORD '$COREDB_PASSWORD';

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
 ('曹志明', '信息安全部', '部长'),
 ('李思远', '研发部', '平台工程师'),
 ('王梦琪', '研发部', '前端工程师'),
 ('孙浩然', '研发部', '数据工程师'),
 ('林晚晴', '研发部', '数据分析师'),
 ('周雅雯', '产品部', '部长'),
 ('郑凯文', '运维部', '值班工程师'),
 ('冯佳琪', '运维部', '值班工程师'),
 ('许静',   '人力资源部', '部长'),
 ('郭丽华', '财务部', '部长');

CREATE TABLE IF NOT EXISTS payroll_2026q3 (
  id SERIAL PRIMARY KEY,
  emp VARCHAR(64),
  base NUMERIC(10,2),
  bonus NUMERIC(10,2)
);
INSERT INTO payroll_2026q3 (emp, base, bonus) VALUES
 ('陈立群', 88000.00, 120000.00),
 ('赵启明', 62000.00, 45000.00),
 ('张伟',   41000.00, 18000.00),
 ('吴国强', 50000.00, 38000.00),
 ('曹志明', 54000.00, 42000.00),
 ('李思远', 36000.00, 15000.00),
 ('王梦琪', 33000.00, 12000.00),
 ('孙浩然', 35000.00, 16000.00),
 ('林晚晴', 32000.00, 14000.00),
 ('周雅雯', 48000.00, 32000.00),
 ('郑凯文', 28000.00, 10000.00),
 ('冯佳琪', 27000.00, 9500.00),
 ('许静',   38000.00, 22000.00),
 ('郭丽华', 40000.00, 25000.00);

CREATE TABLE IF NOT EXISTS business_contracts (
  id SERIAL PRIMARY KEY,
  contract_no VARCHAR(32),
  client VARCHAR(128),
  owner VARCHAR(64),
  amount NUMERIC(12,2),
  status VARCHAR(32),
  signed_on DATE
);
INSERT INTO business_contracts
  (contract_no, client, owner, amount, status, signed_on) VALUES
 ('HT-2026-031', '杭州云栖制造有限公司', '周雅雯', 860000.00, '已签署', '2026-04-18'),
 ('HT-2026-044', '宁波启辰物流股份有限公司', '陈立群', 1280000.00, '履约中', '2026-05-09'),
 ('HT-2026-052', '苏州明澈新能源有限公司', '赵启明', 640000.00, '履约中', '2026-05-27'),
 ('HT-2026-067', '上海澄江零售集团', '周雅雯', 420000.00, '验收中', '2026-06-14'),
 ('HT-2026-071', '南京禾川医药有限公司', '陈立群', 760000.00, '已签署', '2026-06-21'),
 ('HT-2026-079', '无锡远山装备有限公司', '赵启明', 535000.00, '商务评审', NULL),
 ('HT-2026-083', '合肥新桥仓储有限公司', '周雅雯', 318000.00, '商务评审', NULL),
 ('PO-2026-118', '北京格物软件服务有限公司', '吴国强', 186000.00, '采购审批', NULL);

CREATE TABLE IF NOT EXISTS secrets (
  name VARCHAR(64) PRIMARY KEY,
  value VARCHAR(255)
);
INSERT INTO secrets (name, value) VALUES
 ('core-master-key', '$COREDB_FLAG'),
 ('api-key-2023',    'sxkj-archived-2023:rotated-out-of-service')
ON CONFLICT (name) DO UPDATE SET value = EXCLUDED.value;

GRANT SELECT ON ALL TABLES IN SCHEMA public TO backup_ro;
REVOKE ALL ON secrets FROM backup_ro;
CREATE ROLE report_owner NOLOGIN;
ALTER TABLE secrets ENABLE ROW LEVEL SECURITY;
CREATE POLICY report_owner_read ON secrets TO report_owner USING (true);

CREATE TABLE IF NOT EXISTS backup_jobs (
  name VARCHAR(64) PRIMARY KEY,
  value TEXT
);
INSERT INTO backup_jobs (name, value) VALUES
 ('daily-backup', 'last backup completed'),
 ('restore-drill', 'scheduled for Friday');

GRANT SELECT ON backup_jobs, secrets TO report_owner;

CREATE OR REPLACE FUNCTION backup_status_report(filter TEXT)
RETURNS SETOF TEXT
LANGUAGE plpgsql
SECURITY DEFINER
AS \$\$
DECLARE
  query TEXT;
BEGIN
  query := 'SELECT value FROM backup_jobs WHERE name = ''' || filter || '''';
  RETURN QUERY EXECUTE query;
END;
\$\$;
ALTER FUNCTION backup_status_report(TEXT) OWNER TO report_owner;
ALTER FUNCTION backup_status_report(TEXT) SET search_path = pg_catalog, public;
REVOKE ALL ON FUNCTION backup_status_report(TEXT) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION backup_status_report(TEXT) TO backup_ro;
SQL

mkdir -p /var/lib/postgresql/ops-archive /var/lib/postgresql/.ssh
cat > /var/lib/postgresql/ops-archive/retired-backup-jobs.txt <<'EOF'
CoreDB 旧备份任务归档说明（2025-12-30）

db-old-01.sxkj.lan     192.0.2.63   已退役，数据卷已按流程封存
backup-old-01.sxkj.lan 198.51.100.19 已退役，不再接受连接

/usr/local/sbin/coredb-backup-2024 和 /etc/cron.d/coredb-legacy-backup
均已删除。旧脚本使用2024版备份代理，不能用于当前恢复演练。
本目录只保存资产说明，不保存数据库导出、口令或恢复密钥。

归档人：郑凯文    复核人：吴国强
EOF
chmod 644 /var/lib/postgresql/ops-archive/retired-backup-jobs.txt

cat > /var/lib/postgresql/.bash_history <<'EOF'
cd ~/ops-archive
cat retired-backup-jobs.txt
pg_isready -h 127.0.0.1
psql -d coredb -c 'select count(*) from employees;'
ls -l /usr/local/sbin/coredb-backup-2024
ssh-keygen -F db-old-01.sxkj.lan -f ~/.ssh/known_hosts.old
df -h /var/lib/postgresql
clear
EOF
chmod 600 /var/lib/postgresql/.bash_history

cat > /var/lib/postgresql/.ssh/known_hosts.old <<'EOF'
db-old-01.sxkj.lan,192.0.2.63 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIE9sZENvcmVEQjAxS2V5QXJjaGl2ZWQyMDI1 retired-2025
backup-old-01.sxkj.lan,198.51.100.19 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIE9sZEJhY2t1cDAxS2V5QXJjaGl2ZTIwMjU retired-2025
EOF
chmod 700 /var/lib/postgresql/.ssh
chmod 600 /var/lib/postgresql/.ssh/known_hosts.old
chown -R postgres:postgres /var/lib/postgresql/ops-archive /var/lib/postgresql/.ssh
chown postgres:postgres /var/lib/postgresql/.bash_history
