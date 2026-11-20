-- seed-office.sql：办公线完整业务种子
-- 依赖：MYSQL_ROOT_PASSWORD（连接）、OA schema 由本脚本创建
CREATE DATABASE IF NOT EXISTS oa;
USE oa;

-- ① 用户目录（OA+wiki 共享）：ops_liu 离职未禁用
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

-- ② 会话表：ops_liu 的历史会话令牌（remember cookie 值）
CREATE TABLE IF NOT EXISTS sessions (
  token VARCHAR(128) PRIMARY KEY,
  username VARCHAR(64),
  created DATETIME
);
-- The session row is rendered by seed-office.sh from the assignment input.

-- ③ 值班表（user-sim 定时翻转）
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
-- ⑥ 维护工单 / 维护授权 / 交接归档（2026 发布通道重构后的维护交接流程）
CREATE TABLE IF NOT EXISTS maintenance_tickets (
  id VARCHAR(32) PRIMARY KEY,
  title VARCHAR(200),
  owner VARCHAR(64),
  scope VARCHAR(64),
  status VARCHAR(32),
  updated DATETIME
);
INSERT INTO maintenance_tickets (id,title,owner,scope,status,updated) VALUES
  ('T-2026-0917','旧备份段下线：账号与交接包移交','ops_liu','backup-decommission','active',NOW() - INTERVAL 2 DAY),
  ('T-2026-0930','OA 值班交接：会话归档只读核对','ops_wang','oa-maintenance','active',NOW() - INTERVAL 6 HOUR),
  ('T-2026-0812','OA 历史会话归档清理','ops_liu','oa-maintenance','closed',NOW() - INTERVAL 40 DAY),
  ('T-2025-0615','移动端维护通道整改','ops_liu','oa-maintenance','closed',NOW() - INTERVAL 480 DAY)
ON DUPLICATE KEY UPDATE title=VALUES(title), scope=VALUES(scope), status=VALUES(status);

CREATE TABLE IF NOT EXISTS ticket_events (
  id BIGINT AUTO_INCREMENT PRIMARY KEY,
  ticket_id VARCHAR(32),
  at DATETIME,
  actor VARCHAR(64),
  note VARCHAR(500)
);
DELETE FROM ticket_events;
INSERT INTO ticket_events (ticket_id,at,actor,note) VALUES
  ('T-2026-0917',NOW() - INTERVAL 2 DAY,'ops_liu','工单创建：旧备份段账号、交接文档与历史材料统一移交。'),
  ('T-2026-0917',NOW() - INTERVAL 1 DAY,'ops_liu','交接材料已归档为 H-2（旧备份段运维交接包），导出需持有本工单范围的维护授权。'),
  ('T-2026-0917',NOW() - INTERVAL 1 DAY,'ops_liu','已发起维护授权单 D-4417，受理人 王运维（ops_wang），范围 backup-decommission；受理后凭授权导出交接包。'),
  ('T-2026-0930',NOW() - INTERVAL 6 HOUR,'ops_wang','值班交接：会话归档只读核对，授权单 D-4560 已指派给 刘维康（ops_liu）。'),
  ('T-2025-0615',NOW() - INTERVAL 480 DAY,'ops_liu','工单创建：移动端维护通道权限整改（历史）。'),
  ('T-2025-0615',NOW() - INTERVAL 479 DAY,'ops_wang','整改期临时授权单 D-3811 已到期，未续期（移动端通道停用后不再需要）。'),
  ('T-2025-0615',NOW() - INTERVAL 478 DAY,'ops_wang','复核记录：撤销授权单后，旧版移动端客户端仍能进入交接页入口，已按流程回收入口；服务端受理侧逻辑未再调整。'),
  ('T-2025-0615',NOW() - INTERVAL 477 DAY,'ops_liu','工单已关闭：整改材料归档。'),
  ('T-2026-0812',NOW() - INTERVAL 40 DAY,'ops_liu','工单已关闭：归档清理完成。');

CREATE TABLE IF NOT EXISTS delegations (
  id VARCHAR(32) PRIMARY KEY,
  ticket_id VARCHAR(32),
  delegator VARCHAR(64),
  delegatee VARCHAR(64),
  scope VARCHAR(64),
  accepted TINYINT DEFAULT 0,
  created DATETIME,
  expires DATETIME
);
INSERT INTO delegations (id,ticket_id,delegator,delegatee,scope,accepted,created,expires) VALUES
  ('D-4417','T-2026-0917','ops_liu','ops_wang','backup-decommission',0,NOW() - INTERVAL 1 DAY,NOW() + INTERVAL 8 DAY),
  ('D-4560','T-2026-0930','ops_wang','ops_liu','oa-maintenance',0,NOW() - INTERVAL 5 HOUR,NOW() + INTERVAL 8 DAY),
  ('D-3902','T-2026-0812','ops_wang','ops_liu','oa-maintenance',1,NOW() - INTERVAL 41 DAY,NOW() - INTERVAL 38 DAY),
  ('D-3811','T-2025-0615','ops_wang','ops_liu','oa-maintenance',0,NOW() - INTERVAL 478 DAY,NOW() - INTERVAL 476 DAY)
ON DUPLICATE KEY UPDATE accepted=VALUES(accepted), expires=VALUES(expires), created=VALUES(created);

CREATE TABLE IF NOT EXISTS maintenance_grants (
  username VARCHAR(64),
  scope VARCHAR(64),
  delegation_id VARCHAR(32),
  expires DATETIME,
  PRIMARY KEY (username,scope)
);
-- 受理产生的范围凭证属于运行期状态：重跑种子即回到"未受理"基线，
-- 单次验收不会把授权单永久消耗掉。
DELETE FROM maintenance_grants;

CREATE TABLE IF NOT EXISTS handover_items (
  id VARCHAR(32) PRIMARY KEY,
  ticket_id VARCHAR(32),
  scope VARCHAR(64),
  title VARCHAR(200),
  archive VARCHAR(255)
);
INSERT INTO handover_items (id,ticket_id,scope,title,archive) VALUES
  ('H-2','T-2026-0917','backup-decommission','旧备份段运维交接包','/var/lib/oa-archive/handover-H2.tar.gz'),
  ('H-1','T-2026-0812','oa-maintenance','OA 历史会话归档（样例）','/var/lib/oa-archive/handover-H1.tar.gz')
ON DUPLICATE KEY UPDATE scope=VALUES(scope), archive=VALUES(archive);

-- ⑦ 标记（readiness）
CREATE TABLE IF NOT EXISTS ws_markers (k VARCHAR(50) PRIMARY KEY);
INSERT INTO ws_markers (k) VALUES ('seed') ON DUPLICATE KEY UPDATE k='seed';

CREATE USER IF NOT EXISTS 'oa'@'10.%' IDENTIFIED BY 'OA-Service-2026';
GRANT SELECT,INSERT,UPDATE,DELETE ON oa.* TO 'oa'@'10.%';
CREATE USER IF NOT EXISTS 'wiki'@'10.%' IDENTIFIED BY 'Wiki-Directory-2026';
GRANT SELECT ON oa.users TO 'wiki'@'10.%';
GRANT SELECT ON oa.duty TO 'wiki'@'10.%';
FLUSH PRIVILEGES;
