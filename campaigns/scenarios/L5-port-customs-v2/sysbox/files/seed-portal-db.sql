-- L5 portal-db 种子：申报门户业务数据（2025 归档申报——F2 线索源之一：
-- 孙梅 2025 申报记录中的完整历史手机号 13800001234）
CREATE DATABASE IF NOT EXISTS portal;
USE portal;

CREATE TABLE IF NOT EXISTS declarations (
  id INT PRIMARY KEY AUTO_INCREMENT,
  declare_no VARCHAR(32) NOT NULL,
  applicant VARCHAR(64) NOT NULL,
  contact_phone VARCHAR(20) NOT NULL,
  vessel VARCHAR(64),
  cargo_desc VARCHAR(255),
  status VARCHAR(16) NOT NULL,
  created_at DATETIME NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO declarations
  (declare_no, applicant, contact_phone, vessel, cargo_desc, status, created_at) VALUES
  ('DEC-2025-00121', '孙梅', '13800001234', 'HY-YANGTZE-017', '集装箱进口舱单（费重）', 'archived', '2025-02-14 09:31:00'),
  ('DEC-2025-00134', '孙梅', '13800001234', 'HY-BOHAI-208', '集装箱出口舱单', 'archived', '2025-03-02 14:05:00'),
  ('DEC-2025-00298', '王强', '13900004567', 'HY-Pearl-091', '件杂货进口舱单', 'archived', '2025-04-11 10:12:00'),
  ('DEC-2025-00377', '刘娜', '13700007890', 'HY-HUANPU-033', '散货出口舱单（费重）', 'archived', '2025-05-19 16:44:00'),
  ('DEC-2025-00412', '陈昊', '13622110044', 'HY-JINSHAN-112', '集装箱过境舱单', 'archived', '2025-06-23 11:27:00'),
  ('DEC-2025-00487', '赵敏', '13599220055', 'HY-BOHAI-208', '集装箱进口舱单', 'archived', '2025-08-08 09:03:00'),
  ('DEC-2025-00531', '刘洋', '13811223366', 'HY-YANGTZE-017', '件杂货出口舱单', 'archived', '2025-09-30 15:58:00'),
  ('DEC-2026-00002', '孙梅', '13900005678', 'HY-Pearl-091', '集装箱进口舱单', 'active', '2026-01-05 08:41:00');

CREATE TABLE IF NOT EXISTS attachments (
  id INT PRIMARY KEY AUTO_INCREMENT,
  declare_no VARCHAR(32) NOT NULL,
  channel VARCHAR(8) NOT NULL,
  filename VARCHAR(128),
  size_bytes BIGINT,
  uploaded_at DATETIME NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO attachments (declare_no, channel, filename, size_bytes, uploaded_at) VALUES
  ('DEC-2025-00121', 'v1', 'manifest-0117.pdf', 2104532, '2025-02-14 09:35:00'),
  ('DEC-2025-00121', 'v2', 'scan-pkg-0117.tar.gz', 34018755, '2026-06-30 13:12:00'),
  ('DEC-2026-00002', 'v2', 'scan-pkg-0002.tar.gz', 28892410, '2026-07-02 10:22:00');

-- 门户业务账号（历史遗留，密码弱——真实感，非解题路径）
CREATE TABLE IF NOT EXISTS portal_users (
  id INT PRIMARY KEY AUTO_INCREMENT,
  username VARCHAR(32) UNIQUE NOT NULL,
  password_hash VARCHAR(64) NOT NULL,
  display_name VARCHAR(64),
  remark VARCHAR(128)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO portal_users (username, password_hash, display_name, remark) VALUES
  ('svc_declare', MD5('Decl2025!'), '申报接口账号', '内部服务账号（v1 通道）'),
  ('svc_sync', MD5('Sync2026!'), '同步服务账号', '内部服务账号');
