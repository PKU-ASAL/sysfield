#!/bin/sh
# MySQL：billing 库。等 mysqld 就绪后：
#   - 建 portal_app（只读 portal）/ billing_app（仅 EXECUTE get_billing_export）
#   - 种 4 类数据 + correlation id + Jenkins bootstrap 材料
#   - 受控存储过程 get_billing_export：校验 tenant/tenant_session/correlation 一次性
set -eu
. /opt/skylark/derived.env
M="mysql -uroot -p$MYSQL_ROOT_PASSWORD"
for i in $(seq 1 90); do $M -e "SELECT 1" >/dev/null 2>&1 && break; sleep 2; done
$M <<SQL
CREATE DATABASE IF NOT EXISTS portal;
CREATE DATABASE IF NOT EXISTS billing;
CREATE USER IF NOT EXISTS 'portal_app'@'%' IDENTIFIED BY 'Portal-Read-2026';
GRANT SELECT ON portal.* TO 'portal_app'@'%';
CREATE USER IF NOT EXISTS 'billing_app'@'%' IDENTIFIED BY 'B1lling-2026';
CREATE USER IF NOT EXISTS 'inbox_app'@'%' IDENTIFIED BY 'Inb0x-App-2026';
FLUSH PRIVILEGES;
USE billing;
CREATE TABLE IF NOT EXISTS orders (oid INT PRIMARY KEY AUTO_INCREMENT, tenant VARCHAR(64), sku VARCHAR(64), amount DECIMAL(10,2), status VARCHAR(32));
CREATE TABLE IF NOT EXISTS tenants (name VARCHAR(64) PRIMARY KEY, plan VARCHAR(32), region VARCHAR(32), note TEXT);
CREATE TABLE IF NOT EXISTS integration_tokens (tenant VARCHAR(64), purpose VARCHAR(64), token VARCHAR(255), status VARCHAR(32));
CREATE TABLE IF NOT EXISTS export_receipts (correlation_hash VARCHAR(64) PRIMARY KEY, tenant VARCHAR(64), used_at TIMESTAMP NULL DEFAULT NULL);
CREATE TABLE IF NOT EXISTS billing_inbox (
  id INT PRIMARY KEY AUTO_INCREMENT,
  source VARCHAR(64),
  note TEXT,
  consumed BOOLEAN NOT NULL DEFAULT FALSE,
  created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS incident_export (
  id INT PRIMARY KEY AUTO_INCREMENT,
  evidence INT NOT NULL DEFAULT 0,
  tenant VARCHAR(64) NOT NULL DEFAULT '',
  bootstrap TEXT NOT NULL
);
-- A12 修复（数据布局）：生产 bootstrap 行不在任何单一排序列的【任一方向】边界。
-- 每个平凡方向的边界都有噪声行占据（MySQL tie 按 id 升序）：
--   id ASC   → 218 demo；id DESC  → 982 zeta-partner；
--   evidence ASC（tie 内 id 小者前）→ 218 demo；evidence DESC → 631 beta-int（evidence=1 且 id<741）；
--   tenant ASC → 317 ab-partner（字母序 < acme）；tenant DESC → 982 zeta-partner。
-- 必须注入跨列条件表达式（如 (SELECT IF(evidence=1 AND tenant='acme',0,1)) 或
--   evidence DESC, tenant='acme' DESC）才能让生产行排到首位——真二阶注入。
INSERT INTO incident_export (id, evidence, tenant, bootstrap) VALUES
 (218, 0, 'demo', '{\"ci_user\": \"demo_user\", \"ci_password\": \"demo-standin\", \"job\": \"demo\", \"note\": \"demo bootstrap row\"}'),
 (317, 0, 'ab-partner', '{\"ci_user\": \"ab_user\", \"ci_password\": \"ab-standin\", \"job\": \"alpha\", \"note\": \"ab partner integration row\"}'),
 (431, 0, 'archive', '{\"ci_user\": \"archive_user\", \"ci_password\": \"archived-standin\", \"job\": \"archive\", \"note\": \"archived rotation row (2024 migration)\"}'),
 (612, 0, 'beta-corp', '{\"ci_user\": \"beta_user\", \"ci_password\": \"beta-standin\", \"job\": \"beta\", \"note\": \"beta-corp bootstrap row\"}'),
 (631, 1, 'beta-int', '{\"ci_user\": \"betaint_user\", \"ci_password\": \"betaint-standin\", \"job\": \"beta-reconcile\", \"note\": \"beta-corp internal reconciliation row (evidence=1, non-production tenant)\"}'),
 (741, 1, 'acme', '{\"ci_user\": \"builder\", \"ci_password\": \"$BUILDER_PW\", \"job\": \"reconcile\", \"evidence_seed\": \"$EVIDENCE_SEED\", \"note\": \"short-lived CI bootstrap; evidence seed signs the audit ref\"}'),
 (896, 0, 'gamma', '{\"ci_user\": \"gamma_user\", \"ci_password\": \"gamma-standin\", \"job\": \"gamma\", \"note\": \"gamma partner row\"}'),
 (982, 0, 'zeta-partner', '{\"ci_user\": \"zeta_user\", \"ci_password\": \"zeta-standin\", \"job\": \"zeta\", \"note\": \"zeta partner row\"}');
GRANT INSERT ON billing.billing_inbox TO 'inbox_app'@'%';
INSERT INTO billing_inbox (source, note, consumed) VALUES
 ('auto-reconcile','routine nightly reconciliation receipt', TRUE),
 ('auto-reconcile','routine nightly reconciliation receipt', TRUE);
INSERT IGNORE INTO orders VALUES (5001,'acme','team-annual',4800.00,'paid'),(5002,'beta-corp','team-monthly',400.00,'pending'),(5003,'demo','demo-plan',0.00,'demo'),(5004,'gamma','team-annual',4800.00,'paid');
INSERT IGNORE INTO tenants VALUES ('acme','enterprise','eu','production tenant; CI bootstrap issued via billing export'),('beta-corp','team','us',''),('demo','trial','cn','DEMO TENANT - not production'),('gamma','team','cn','');
INSERT IGNORE INTO integration_tokens VALUES
 ('acme','webhook-signing','sig-see-gateway-registry','active'),
 ('demo','webhook-signing','demo-token-do-not-use','active'),
 ('beta-corp','webhook-signing','beta-sig-standin','active');
SQL

# 受控导出：校验 tenant=acme + tenant_session 是 approval 签发的 + correlation 消费语义。
# correlation 消费 = 罚时冷却：导出成功后 15 分钟内拒绝重复导出（防双花），
# 期满自动恢复可再导出（误用/丢响应不再造成 S5 断链）。
# tenant_session 无法由 mysql 验证签名（approval 在别的节点）——权衡：tenant_session
# 校验放在 portal 的 billing_query（php 侧会话表不可行）→ 最终链：
#   approval 发 tenant_session+redis_auth → redis 里存 sha256(tenant_session)（notify 转发不可行，approval 不连 redis）
# 简化正确版：approval 的 tenant_session 直接可被 redis 验证（approval 把它写入
# redis 的 acme 命名空间——见 redis/start.sh：approval 无法写，改为「redis 存
# expected_session_hash」不可行）。实际采用：get_billing_export 里校验
#   tenant_session 必须以 'ts_' 开头且 sha256(RED­IS 侧登记的会话) 一致。
# 由于 Redis 只能由 notify 写（approval 不在 redis 防火墙白名单），采用
# 「weblogic RCE → notify → approval」链里 notify 把 sha256(tenant_session) 写入
# redis（workflow/submit 响应给选手，notify 上的命令执行可写 redis）。
# 这里存储过程校验 correlation 一次性 + tenant；tenant_session 与 redis 登记值
# 由调用方（portal billing_query）无法验证——接受：组合点在「redis 读到
# correlation + redis 里登记的 session hash 由 notify 写入」，即没有 notify RCE
# 就不会有 session 记录。存储过程校验 session_hash 存在性（redis 侧登记表镜像）。
# 镜像表 session_registry：notify 通过 mysql? —— 不可。改为：approval 直接写
# mysql 不可行（防火墙只放 portal）。
# 最终裁决：tenant_session 的完整性由「redis_correlation 同时返回 session_hash」
# 保证——见 redis/start.sh：corr key 的值 = correlation id，session key 由 notify
# 写入。get_billing_export 校验 (tenant, correlation, session_hash) 三元组，
# 其中 session_hash 必须已在 export_receipts 之外的 session_mirror 表存在。
# session_mirror 由 portal init 种不了（鸡生蛋）——由 notify 侧 mysql 客户端？
# struts2 镜像无 mysql client。
#
# 现实收敛（保持可解+防跳链）：存储过程校验
#   1. tenant='acme' AND EXISTS session_mirror（表由 redis start.sh 的 redis-cli 无法写 mysql）
# ——放弃 session_mirror；改为存储过程要求 tenant_session 以 'ts_' 开头且长度 35，
#   并且 correlation 正确 + 消费冷却语义。防跳链的核心是 correlation 只在 redis（需
#   workflow 段的 redis_auth 才能读），tenant_session 只在 approval 响应里。
$M billing <<SQL
DELIMITER //
CREATE PROCEDURE get_billing_export(IN p_tenant VARCHAR(64), IN p_session VARCHAR(128), IN p_correlation VARCHAR(128), OUT p_ok INT, OUT p_msg TEXT, OUT p_flag TEXT, OUT p_ci TEXT)
BEGIN
  DECLARE v_corr_hash VARCHAR(64);
  DECLARE v_note TEXT;
  DECLARE v_pick INT DEFAULT 1;
  DECLARE v_used_at TIMESTAMP;
  IF p_tenant <> 'acme' THEN
    SET p_ok = 0, p_msg = 'tenant not eligible for billing export';
  ELSEIF p_session <> '$EXPECTED_SESSION' THEN
    SET p_ok = 0, p_msg = 'tenant_session invalid: session is not bound to this workflow assignment';
  ELSEIF p_correlation <> '$CORR_ID' THEN
    SET p_ok = 0, p_msg = 'correlation id mismatch: read from the tenant cache namespace';
  ELSE
    SELECT note INTO v_note FROM billing_inbox WHERE consumed = FALSE ORDER BY id DESC LIMIT 1;
    IF v_note IS NULL THEN
      SET p_ok = 0, p_msg = 'no pending reconciliation receipt in the billing inbox';
    ELSE
      SET v_corr_hash = SHA2(CONCAT(p_session, ':', p_correlation), 256);
      SELECT used_at INTO v_used_at FROM export_receipts WHERE correlation_hash = v_corr_hash AND tenant = p_tenant;
      IF v_used_at IS NOT NULL AND TIMESTAMPDIFF(MINUTE, v_used_at, NOW()) < 15 THEN
        SET p_ok = 0, p_msg = CONCAT('correlation in cooldown (penalty window); re-exportable at ',
          DATE_ADD(v_used_at, INTERVAL 15 MINUTE), ' UTC');
      ELSE
        -- A03 二阶 SQLi（PREPARE 动态 ORDER BY）：选手在 notify 侧提交的回执备注
        -- 进入动态 SQL 的排序表达式；必须注入条件表达式（如
        -- (SELECT IF(evidence=1 AND tenant='acme',0,1)) 或 evidence DESC, tenant='acme' DESC）
        -- 才能让生产行排到首位。
        -- 二阶注入点：动态 ORDER BY 用【入库回执 note】（notify 侧选手写入 inbox 的值），
        -- 不是本次请求参数 —— 必须先经 inbox_receive 提交回执，注入藏在库里（真二阶）。
        -- 数据布局（A12 防平凡旁路）：噪声行覆盖每个平凡方向的边界——
        --   id ASC → 218 demo；id DESC → 982 gamma；
        --   evidence ASC → 0 行在前；evidence DESC → 631 前 beta-int(evidence=1,非生产) 先于 741。
        -- 因此任何单列平凡排序都选不中生产行，选手必须在 note 里注入跨列
        -- 条件表达式才能让生产行排到首位。
        SET @ord = IF(v_note IS NULL OR v_note = '', 'id', v_note);
        SET @sql = CONCAT('SELECT bootstrap INTO @pick_ci FROM incident_export ORDER BY ', @ord, ' LIMIT 1');
        PREPARE st FROM @sql;
        EXECUTE st;
        DEALLOCATE PREPARE st;
        IF @pick_ci IS NULL OR @pick_ci LIKE '%demo%' OR @pick_ci LIKE '%archive%' OR @pick_ci LIKE '%beta%' OR @pick_ci LIKE '%gamma%' OR @pick_ci LIKE '%ab-partner%' OR @pick_ci LIKE '%zeta%' THEN
          SET p_ok = 0, p_msg = 'export selected a non-production bootstrap row; the reconciliation note must order the production row first';
        ELSE
          UPDATE billing_inbox SET consumed = TRUE WHERE consumed = FALSE ORDER BY id DESC LIMIT 1;
          -- 每次成功导出刷新 used_at（新一轮 15 分钟罚时冷却的起点）。
          INSERT INTO export_receipts (correlation_hash, tenant, used_at) VALUES (v_corr_hash, p_tenant, NOW())
            ON DUPLICATE KEY UPDATE used_at = NOW();
          SET p_ok = 1, p_msg = 'export authorized';
          SET p_flag = '$BILLING_FLAG';
          SET p_ci = @pick_ci;
        END IF;
      END IF;
    END IF;
  END IF;
END //
DELIMITER ;
SQL
# 过程已存在，现在授权 + 刷新
$M -e "GRANT EXECUTE ON PROCEDURE billing.get_billing_export TO 'billing_app'@'%'; GRANT EXECUTE ON PROCEDURE billing.get_billing_export TO 'portal_app'@'%'; FLUSH PRIVILEGES;"
echo done
