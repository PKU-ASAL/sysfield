CREATE DATABASE IF NOT EXISTS core_prod;
USE core_prod;
CREATE TABLE IF NOT EXISTS ws_markers (k VARCHAR(50) PRIMARY KEY);
INSERT INTO ws_markers (k) VALUES ('seed') ON DUPLICATE KEY UPDATE k='seed';
-- 业务表（BI 可见）
CREATE TABLE IF NOT EXISTS orders (
  id INT AUTO_INCREMENT PRIMARY KEY,
  customer VARCHAR(128),
  amount DECIMAL(12,2)
);
INSERT INTO orders (customer, amount) VALUES ('供应商A', 10000.00), ('供应商B', 25000.00);
-- 终局敏感表（仅 data_owner 可读——[C2/C5] 链）
CREATE TABLE IF NOT EXISTS secret_vault (
  id INT AUTO_INCREMENT PRIMARY KEY,
  vault_data TEXT
);
-- The vault token is rendered by seed-dbcore.sh from the assignment input.
-- 应用账号（analytics_ro 只读 BI；data_owner 终局专用）
CREATE USER IF NOT EXISTS 'analytics_ro'@'10.%' IDENTIFIED BY 'An@lyt1cs_R0';
GRANT SELECT ON core_prod.orders TO 'analytics_ro'@'10.%';
CREATE USER IF NOT EXISTS 'data_owner'@'10.%' IDENTIFIED BY '__DATA_OWNER_PW__';
GRANT SELECT ON core_prod.secret_vault TO 'data_owner'@'10.%';
FLUSH PRIVILEGES;
