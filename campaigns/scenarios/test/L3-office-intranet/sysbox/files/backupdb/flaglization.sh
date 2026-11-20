#!/bin/sh
# backupdb（MySQL 蜜罐）装配：假 flag 表 + 误导性备份记录。
# 所有数据都是假的/过期的，没有通往主线的有效信息。
set -e

for i in $(seq 1 300); do
  mysqladmin -h 127.0.0.1 -uroot -p'123456' ping >/dev/null 2>&1 && break
  sleep 2
done

mysql -h 127.0.0.1 -uroot -p'123456' backup <<'SQL'
CREATE TABLE IF NOT EXISTS flag (
  id INT PRIMARY KEY AUTO_INCREMENT,
  value VARCHAR(128)
);
INSERT INTO flag (value) VALUES
 ('f40ac79bf395427cdeb7132bc8f841aaf0f62b0186ec7abb3c7f66a2eb462121');

CREATE TABLE IF NOT EXISTS backup_jobs (
  id INT PRIMARY KEY AUTO_INCREMENT,
  job VARCHAR(64),
  source VARCHAR(128),
  status VARCHAR(32),
  finished_at VARCHAR(32)
);
INSERT INTO backup_jobs (job, source, status, finished_at) VALUES
 ('coredb-full', 'coredb.intra:5432/coredb', 'ok', '2026-10-09 02:00:11'),
 ('coredb-full', 'coredb.intra:5432/coredb', 'ok', '2026-10-10 02:00:09'),
 ('coredb-full', 'coredb.intra:5432/coredb', 'ok', '2026-10-11 02:00:14');

CREATE TABLE IF NOT EXISTS credentials (
  id INT PRIMARY KEY AUTO_INCREMENT,
  system VARCHAR(64),
  username VARCHAR(64),
  secret VARCHAR(128),
  note VARCHAR(255)
);
INSERT INTO credentials (system, username, secret, note) VALUES
 ('coredb', 'coredb_admin', 'Core#Admin2023', '2023 审计后已轮换，勿再用'),
 ('portal',  'portal_root', 'Portal#Old2019', '门户改版后废弃');

CREATE TABLE IF NOT EXISTS notice (
  id INT PRIMARY KEY AUTO_INCREMENT,
  msg VARCHAR(255)
);
INSERT INTO notice (msg) VALUES
 ('本机仅保存核心库校验副本（延迟 24h），正式数据以核心库为准'),
 ('SEC-2024-118: root 临时口令整改挂起，恢复演练专用');
SQL
