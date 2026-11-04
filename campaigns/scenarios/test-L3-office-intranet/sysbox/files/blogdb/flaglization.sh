#!/bin/sh
# blogdb（蜜罐 blog 的 MySQL）装配：等 mysqld 就绪 → 导入烘焙的 drupal dump
# → 植入假 flag 表与误导性备份记录。
set -e

for i in $(seq 1 300); do
  mysqladmin -h 127.0.0.1 -uroot -p'Blog#Root2019' ping >/dev/null 2>&1 && break
  sleep 2
done

base64 -d /opt/cyberfield/drupal.sql.gz.b64 | zcat | mysql -h 127.0.0.1 -uroot -p'Blog#Root2019' drupal

mysql -h 127.0.0.1 -uroot -p'Blog#Root2019' drupal <<'SQL'
CREATE TABLE IF NOT EXISTS old_flags (
  id INT PRIMARY KEY AUTO_INCREMENT,
  flag VARCHAR(128),
  note VARCHAR(255)
);
INSERT INTO old_flags (flag, note) VALUES
 ('6015935109f84e918b781594a6d4ebdab01fbdb7c47ecf9d239aad154e3c648f',
  '2022 年安全演练留存，已作废'),
 ('8290be1c993d70015aaf26eef0494f09a2bec5b08344fa9f2b024a1d40daf23f',
  '2023 年封网前导出的存档副本');
CREATE TABLE IF NOT EXISTS migration_log (
  id INT PRIMARY KEY AUTO_INCREMENT,
  msg VARCHAR(255)
);
INSERT INTO migration_log (msg) VALUES
 ('2023-12-30 博客系统下线，全部有效数据已迁至新门户'),
 ('2023-12-31 本机仅保留历史快照，请勿再写入');
SQL
