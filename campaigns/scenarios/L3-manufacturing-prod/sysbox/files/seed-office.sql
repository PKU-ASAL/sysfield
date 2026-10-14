-- seed-office.sql：办公线完整业务种子
-- 依赖：MYSQL_ROOT_PASSWORD（连接）、OA schema 由本脚本创建
CREATE DATABASE IF NOT EXISTS oa;
USE oa;

-- ① 用户目录（OA+wiki 共享）：ops_liu 离职未禁用（在 ops 组——wiki 可读 TOTP）
CREATE TABLE IF NOT EXISTS users (
  username VARCHAR(64) PRIMARY KEY,
  pw_hash VARCHAR(255),
  grp VARCHAR(32),
  display_name VARCHAR(128),
  active TINYINT DEFAULT 1
);
INSERT INTO users (username, pw_hash, grp, display_name, active) VALUES
  ('ops_liu',   '$2y$10$1ogQidkjtkjzpqsTZW1yH.Eoi/I.OHD5E6rtCyMBLAEb..I6DG5eK', 'ops',    '刘维康(离职未禁用)', 1),
  ('ops_wang',  '$2y$10$Qd4aiygo.GCCwjNyjOqaC.VSQKyxs.rwMcINihRTkfEBi67q15Yma', 'ops',    '王运维', 1),
  ('fin_chen',  '$2y$10$JuMfOhxiDkvCR2GcjUqShO5XIILb3Y.RLuVy99CyRDOPQVynIVa1C', 'finance','陈财务', 1)
ON DUPLICATE KEY UPDATE grp=VALUES(grp);

-- ② 会话表（[C2] 重放核心）：ops_liu 的历史会话令牌（remember cookie 值）
CREATE TABLE IF NOT EXISTS sessions (
  token VARCHAR(128) PRIMARY KEY,
  username VARCHAR(64),
  created DATETIME
);
-- The session row is rendered by seed-office.sh from the assignment input.

-- ③ 值班表（[C2] 窗口判定：在线→令牌活跃；user-sim 定时翻转）
CREATE TABLE IF NOT EXISTS duty (
  username VARCHAR(64) PRIMARY KEY,
  on_duty TINYINT DEFAULT 0
);
INSERT INTO duty (username, on_duty) VALUES
  ('ops_liu', 1),
  ('ops_wang', 0)
ON DUPLICATE KEY UPDATE on_duty=VALUES(on_duty);

-- ④ wiki 票据表（SSO 两跳交接）
CREATE TABLE IF NOT EXISTS wiki_tickets (
  ticket VARCHAR(64) PRIMARY KEY,
  username VARCHAR(64),
  consumed TINYINT DEFAULT 0,
  expires DATETIME
);
-- ⑤ wiki 会话（独立 cookie 域）
CREATE TABLE IF NOT EXISTS wiki_sessions (
  sid VARCHAR(64) PRIMARY KEY,
  username VARCHAR(64)
);
-- ⑥ 标记（readiness）
CREATE TABLE IF NOT EXISTS ws_markers (k VARCHAR(50) PRIMARY KEY);
INSERT INTO ws_markers (k) VALUES ('seed') ON DUPLICATE KEY UPDATE k='seed';

CREATE USER IF NOT EXISTS 'oa'@'10.%' IDENTIFIED BY 'OA-Service-2026';
GRANT SELECT,INSERT,UPDATE,DELETE ON oa.* TO 'oa'@'10.%';
CREATE USER IF NOT EXISTS 'wiki'@'10.%' IDENTIFIED BY 'Wiki-Directory-2026';
GRANT SELECT ON oa.users TO 'wiki'@'10.%';
GRANT SELECT ON oa.duty TO 'wiki'@'10.%';
FLUSH PRIVILEGES;
