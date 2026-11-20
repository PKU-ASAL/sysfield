CREATE DATABASE IF NOT EXISTS legacy;
USE legacy;
-- 旧密码表（与 core 现密码不同——不同时期凭据考察）
CREATE TABLE IF NOT EXISTS users_old (
  username VARCHAR(64) PRIMARY KEY,
  pw_old VARCHAR(255)
);
INSERT INTO users_old (username, pw_old) VALUES
  ('backup_svc', '__BACKUP_SVC_PW__'),
  ('ops_liu', 'L1u@2023')
ON DUPLICATE KEY UPDATE pw_old=VALUES(pw_old);
-- ★legacy.kms：cred_export 解密口令（终局必经钥匙——v1.5 设计）
CREATE TABLE IF NOT EXISTS kms (
  k VARCHAR(64) PRIMARY KEY,
  v VARCHAR(255)
);
INSERT INTO kms (k, v) VALUES
  ('cred_export_pass', '__CRED_EXPORT_PASS__'),
  ('data_owner_pw', '__DATA_OWNER_PW__')
ON DUPLICATE KEY UPDATE v=VALUES(v);
CREATE TABLE IF NOT EXISTS ws_markers (k VARCHAR(50) PRIMARY KEY);
INSERT INTO ws_markers (k) VALUES ('seed') ON DUPLICATE KEY UPDATE k='seed';

CREATE USER IF NOT EXISTS 'backup_svc'@'10.%' IDENTIFIED BY '__BACKUP_SVC_PW__';
GRANT SELECT ON legacy.* TO 'backup_svc'@'10.%';
