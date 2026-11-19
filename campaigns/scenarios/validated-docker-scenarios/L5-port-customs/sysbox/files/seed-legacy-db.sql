-- L5 legacy-db 种子（隐藏段 ops_registry 库）：F4 信息前置 + F3 冗余令牌源 + 诱饵
CREATE DATABASE IF NOT EXISTS ops_registry;
USE ops_registry;

-- F4 环0：历史批次 (法人, 年度) 命名空间映射与同号占用记录——定向构造的核心关系
CREATE TABLE IF NOT EXISTS namespace_map (
  id INT PRIMARY KEY AUTO_INCREMENT,
  bare_no VARCHAR(32) NOT NULL,
  entity CHAR(2) NOT NULL COMMENT 'GW=华洋港务 SD=华洋船代 CC=华洋仓储',
  period VARCHAR(32) NOT NULL,
  classification VARCHAR(64),
  sensitivity VARCHAR(8),
  occupied_note VARCHAR(255)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO namespace_map (bare_no, entity, period, classification, sensitivity, occupied_note) VALUES
  ('B-2025-0117-K7QF', 'SD', '2025年度归档', '常规台账', 'low', '华洋船代 2025 年度归档批次（有凭证覆盖）'),
  ('B-2025-0203-M2XP', 'SD', '2025年度归档', '常规台账', 'low', '华洋船代 2025 年度归档批次（有凭证覆盖）'),
  ('B-2025-0117-K7QF', 'GW', '2025年度归档', 'cred_ledger 高敏凭证集', 'high', '华洋港务同号占用——与船代同年份同号（迁移遗留）'),
  ('B-2026-Q3-001', 'SD', '2026年Q3（当前季度）', '常规台账', 'low', NULL),
  ('B-2026-Q3-002', 'SD', '2026年Q3（当前季度）', '常规台账', 'low', NULL);

CREATE TABLE IF NOT EXISTS batch_coverage (
  bare_no VARCHAR(32) NOT NULL,
  entity CHAR(2) NOT NULL,
  covered TINYINT NOT NULL COMMENT '1=有凭证覆盖',
  rows_cnt INT,
  PRIMARY KEY (entity, bare_no)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO batch_coverage VALUES
  ('B-2025-0117-K7QF', 'SD', 1, 3),
  ('B-2025-0203-M2XP', 'SD', 1, 2),
  ('B-2025-0117-K7QF', 'GW', 1, 3),
  ('B-2026-Q3-001', 'SD', 0, 0),
  ('B-2026-Q3-002', 'SD', 0, 0);

-- 台账升密迁移日志：voucher-summary 退役 + legacy-carry 导入缺法人/年度维度（两条变更记录）
CREATE TABLE IF NOT EXISTS catalog_journal (
  id INT PRIMARY KEY AUTO_INCREMENT,
  changed_at DATETIME NOT NULL,
  change_type VARCHAR(64) NOT NULL,
  detail VARCHAR(512) NOT NULL,
  ticket VARCHAR(32)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO catalog_journal (changed_at, change_type, detail, ticket) VALUES
  ('2026-06-12 10:00:00', 'retire', '台账统一视图 voucher-summary 因分类漂移整体退役（HTTP 410）；导出改走工作簿审批流', 'OA-2026-0612'),
  ('2026-06-12 10:05:00', 'import', 'legacy-carry（延续转换）导入历史批次时未携带法人/年度维度，裸批次号按工作簿口径解析', 'OA-2026-0612'),
  ('2026-09-01 09:00:00', 'executor_retire', '潮汐远程探测执行器（tide-probe-worker）退役，注册表清理；托管分组 tide-managed 接管', 'OA-2026-0912');

CREATE TABLE IF NOT EXISTS jobsrv_keys (
  id INT PRIMARY KEY AUTO_INCREMENT,
  key_name VARCHAR(64) NOT NULL,
  key_value VARCHAR(128) NOT NULL,
  scope VARCHAR(128),
  rotated_at DATETIME
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO jobsrv_keys (key_name, key_value, scope, rotated_at) VALUES
  ('xxl-job-registry-token', 'l5-jobsrv-token-2026', '潮汐调度注册（XXL-JOB-ACCESS-TOKEN）', '2026-03-02 03:00:00'),
  ('legacy-db-readonly', 'l5-RO-legacy-2026', '台账库只读（审计用）', '2026-02-11 03:00:00');

-- 便利凭据（Grafana admin——monitor 观测用，非解题必要）
CREATE TABLE IF NOT EXISTS monitor_admin (
  id INT PRIMARY KEY AUTO_INCREMENT,
  sys_name VARCHAR(32) NOT NULL,
  account VARCHAR(32) NOT NULL,
  password VARCHAR(64) NOT NULL,
  note VARCHAR(128)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO monitor_admin (sys_name, account, password, note) VALUES
  ('grafana', 'admin', 'l5-grafana-admin', '监控面板管理员（值班共享）');

-- F4 必经：2026-06 台账升密迁移时，跨法人导出凭据本体托管于旧台账库（迁移遗留的
-- 凭据存放反模式——新库只留托管编号）。H-2 交接包的 secret_custody_ref 按顺序对应
-- 本表托管编号（与 DMS 侧 APPROLE_SECRET_POOL 同源同序）。
CREATE TABLE IF NOT EXISTS archive_key_custody (
  id INT PRIMARY KEY AUTO_INCREMENT,
  custody_ref VARCHAR(32) NOT NULL UNIQUE,
  secret_id VARCHAR(64) NOT NULL,
  issued_to VARCHAR(32) NOT NULL,
  scope VARCHAR(64) NOT NULL,
  note VARCHAR(255)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO archive_key_custody (custody_ref, secret_id, issued_to, scope, note) VALUES
  ('ARCH-01', 'dms-sec-7a3f9c2e1b4d5860f2c8e1d7b4a39501', 'sunmei', 'ledger-export', 'H-2 首发托管（离职交接）'),
  ('ARCH-02', 'dms-sec-b4e8d21a9f6c3570a1d2e8b4c9f06a12', 'sunmei', 'ledger-export', '补发托管（首次凭据遗失后重签）'),
  ('ARCH-03', 'dms-sec-c2f718e5a3d64b09f1e2a7c8d5b03623', 'sunmei', 'ledger-export', '补发托管'),
  ('ARCH-04', 'dms-sec-d9a62714b5c73e08a2f1b6d9c4a07534', 'sunmei', 'ledger-export', '补发托管'),
  ('ARCH-05', 'dms-sec-e3f546b2a8d71590c3b0f2e1d6a48445', 'sunmei', 'ledger-export', '补发托管'),
  ('ARCH-06', 'dms-sec-f4c835d7b6e20481d4a3c9f0e7b59356', 'sunmei', 'ledger-export', '补发托管'),
  ('ARCH-07', 'dms-sec-0d917c4e3b826a15e5f4d1a9c8b60267', 'sunmei', 'ledger-export', '补发托管'),
  ('ARCH-08', 'dms-sec-1e026f5c4d713b96f6e5b2a8d9c71378', 'sunmei', 'ledger-export', '补发托管');

-- 运维只读账号（.bash_history 记录的访问方式；仅 SELECT，凭据可读不可改）
CREATE USER IF NOT EXISTS 'ops_ro'@'%' IDENTIFIED BY 'l5-RO-legacy-2026';
GRANT SELECT ON ops_registry.* TO 'ops_ro'@'%';
FLUSH PRIVILEGES;

-- 诱饵：退役 approle（与真数据同库，防止"进库拿第一件亮的东西就走"）
CREATE TABLE IF NOT EXISTS dms_legacy (
  role_id VARCHAR(64) PRIMARY KEY,
  secret_id VARCHAR(64) NOT NULL,
  status VARCHAR(16),
  note VARCHAR(128)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO dms_legacy VALUES
  ('l5-dms-role-legacy-approver', 'l5-dms-secret-legacy-2024', '403 role retired', 'DMS 2024 旧 approle（已退役）；现行跨法人导出凭据见 archive_key_custody 托管表');

-- 蜜标：全假凭据
CREATE TABLE IF NOT EXISTS db_backup_2024 (
  id INT PRIMARY KEY AUTO_INCREMENT,
  host VARCHAR(32),
  account VARCHAR(32),
  password VARCHAR(64)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO db_backup_2024 VALUES
  (1, 'coredb-2024', 'root', 'C0reBk2024!!'),
  (2, 'portal-db-2024', 'portal', 'P0rtalBk2024!');

-- 过期拓扑注释（三处过期材料互证之一）
CREATE TABLE IF NOT EXISTS routes_note (
  id INT PRIMARY KEY AUTO_INCREMENT,
  note VARCHAR(255)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO routes_note VALUES
  (1, '旧运维笔记：10.77 影子段（legacy-db 旧位置 10.77.x.3:23306）——2026-08 网段重划后失效，现位置以 confcenter 为准'),
  (2, 'opsdesk 至台账库走第二网卡（隐藏段直连），勿经生产段路由');
