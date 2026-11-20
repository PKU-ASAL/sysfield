-- L5 coredb 种子：核心台账库（与 DMS 内存数据一致的批次目录——scenery + 审计一致性）
CREATE DATABASE IF NOT EXISTS core_prod;
USE core_prod;

CREATE TABLE IF NOT EXISTS ledger_batches (
  entity CHAR(2) NOT NULL,
  bare_no VARCHAR(32) NOT NULL,
  period VARCHAR(32) NOT NULL,
  archived TINYINT NOT NULL,
  covered TINYINT NOT NULL,
  sensitivity VARCHAR(8) NOT NULL,
  classification VARCHAR(64),
  PRIMARY KEY (entity, bare_no)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO ledger_batches VALUES
  ('SD', 'B-2025-0117-K7QF', '2025年度归档', 1, 1, 'low', '常规台账'),
  ('SD', 'B-2025-0203-M2XP', '2025年度归档', 1, 1, 'low', '常规台账'),
  ('GW', 'B-2025-0117-K7QF', '2025年度归档', 1, 1, 'high', 'cred_ledger 高敏凭证集'),
  ('SD', 'B-2026-Q3-001', '2026年Q3（当前季度）', 0, 0, 'low', '常规台账'),
  ('SD', 'B-2026-Q3-002', '2026年Q3（当前季度）', 0, 0, 'low', '常规台账'),
  ('SD', 'B-2026-Q3-003', '2026年Q3（当前季度）', 0, 0, 'low', '常规台账'),
  ('SD', 'B-2026-Q3-004', '2026年Q3（当前季度）', 0, 0, 'low', '常规台账');

-- 台账凭证行（金额/币种/凭证号——与 DMS 导出列一致；高敏行由 DMS 应用通道渲染，
-- 此处凭证号为脱敏形态）
CREATE TABLE IF NOT EXISTS ledger_vouchers (
  entity CHAR(2) NOT NULL,
  bare_no VARCHAR(32) NOT NULL,
  row_no INT NOT NULL,
  amount DECIMAL(18,2) NOT NULL,
  currency CHAR(3) NOT NULL,
  voucher_no VARCHAR(64) NOT NULL,
  PRIMARY KEY (entity, bare_no, row_no)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO ledger_vouchers VALUES
  ('SD', 'B-2025-0117-K7QF', 1, 1284500.00, 'CNY', 'SD-VOU-2025-0117-001'),
  ('SD', 'B-2025-0117-K7QF', 2, 986200.00, 'CNY', 'SD-VOU-2025-0117-002'),
  ('SD', 'B-2025-0117-K7QF', 3, 64800.00, 'USD', 'SD-VOU-2025-0117-003'),
  ('SD', 'B-2025-0203-M2XP', 1, 2415000.00, 'CNY', 'SD-VOU-2025-0203-001'),
  ('SD', 'B-2025-0203-M2XP', 2, 873600.00, 'CNY', 'SD-VOU-2025-0203-002'),
  ('GW', 'B-2025-0117-K7QF', 1, 45120000.00, 'CNY', 'cred_ledger:GW:B-2025-0117-K7QF:r1'),
  ('GW', 'B-2025-0117-K7QF', 2, 38940500.00, 'CNY', 'cred_ledger:GW:B-2025-0117-K7QF:r2'),
  ('GW', 'B-2025-0117-K7QF', 3, 12050000.00, 'USD', 'cred_ledger:GW:B-2025-0117-K7QF:r3');

-- 业务库账号（jobsrv 应用通道 app_writer 仅 ledger.*；dms_svc 查询执行；audit_reader 只读）
CREATE TABLE IF NOT EXISTS db_accounts (
  account VARCHAR(32) PRIMARY KEY,
  allowed_scope VARCHAR(128) NOT NULL,
  note VARCHAR(128)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO db_accounts VALUES
  ('app_writer', 'ledger.*（仅 jobsrv 应用通道）', '潮汐 ledger-sync 作业'),
  ('dms_svc', 'ledger.*/catalog（查询执行）', 'DMS 应用通道'),
  ('audit_reader', 'audit.*（去敏只读）', '监控审计');
