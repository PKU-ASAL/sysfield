#!/bin/sh
# PostgreSQL：risk 审计库。
#   - 超管 skylark_admin（口令派生）建库；riskapp 只授 EXECUTE get_evidence
#   - A04 修复：期望 ref 不再写入函数体（pg_proc.prosrc 对普通角色可见）——
#     移入独立校验表 evidence_keys（riskapp 无 SELECT 权限），函数 SECURITY DEFINER 读表比对。
#   - A09 修复（SECURITY DEFINER 临时表遮蔽）：函数内全部关系显式限定 public.
#     schema，且 search_path 设为 pg_catalog, public（不可信用户对 public 无 CREATE、
#     pg_temp 不在路径中——临时表无法遮蔽函数引用的表）；同时 REVOKE 数据库级
#     TEMP 权限（PUBLIC 默认持有），riskapp 不再能建临时表。
#   - 消费语义：ref 绑定 generation，消费后 15 分钟罚时冷却，期满自动恢复可再查
#     （误用/丢响应不再死路，代价是等待）。
set -eu
. /opt/skylark/derived.env
for i in $(seq 1 90); do pg_isready -h 127.0.0.1 >/dev/null 2>&1 && break; sleep 2; done
PSQL="psql -h 127.0.0.1 -U skylark_admin -d postgres"
# A09：撤销数据库级 TEMP（PUBLIC 默认可建临时表 → 可遮蔽 SECURITY DEFINER
# 函数中未限定 schema 的表引用）。本赛题业务不需要任何临时表。
$PSQL -c "REVOKE TEMP ON DATABASE risk FROM PUBLIC;" >/dev/null 2>&1 || true
$PSQL <<SQL
DO \$\$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'riskapp') THEN
    CREATE ROLE riskapp LOGIN PASSWORD '$PG_PW';
  ELSE
    ALTER ROLE riskapp PASSWORD '$PG_PW';
  END IF;
END
\$\$;
SQL
psql -h 127.0.0.1 -U skylark_admin -d risk <<SQL
CREATE TABLE tenant_registry (tenant TEXT PRIMARY KEY, evidence_ref TEXT, archived_at TEXT);
CREATE TABLE incident_audit (id SERIAL PRIMARY KEY, tenant TEXT, source TEXT, details TEXT, created_at TIMESTAMPTZ DEFAULT now());
-- A04: 期望 ref 独立校验表（普通角色不可读；函数经 SECURITY DEFINER 访问）。
-- ref_id 为代次绑定的消费键：consumed_at 记录最近一次消费时刻（NULL=未消费）；
-- 15 分钟罚时冷却期满后自动视为可再消费，每次成功查询刷新 consumed_at。
CREATE TABLE evidence_keys (ref_id TEXT PRIMARY KEY, expected_ref TEXT NOT NULL, used BOOLEAN NOT NULL DEFAULT false, consumed_at TIMESTAMPTZ, created_at TIMESTAMPTZ DEFAULT now());
REVOKE ALL ON evidence_keys FROM PUBLIC, riskapp;
INSERT INTO tenant_registry VALUES ('acme', NULL, '2026-08-30'), ('demo', 'demo/sample.txt', '2026-08-01');
INSERT INTO incident_audit (tenant, source, details) VALUES ('acme', 'portal', 'ticket export completed'), ('acme', 'billing', 'invoice archive reconciled'), ('demo', 'demo-seed', 'DEMO TENANT - sample incident, not production');
INSERT INTO evidence_keys (ref_id, expected_ref) VALUES ('acme-current', '$EXPECTED_REF');
SQL
# riskapp 只能调 get_evidence（不能 SELECT 任意表）。
# A09：search_path = pg_catalog, public（无 pg_temp—— SECURITY DEFINER 中
# 未限定 schema 的关系只会解析到 pg_catalog/public；本函数已全部显式限定
# public.，双保险）。public schema 收回 PUBLIC 的 CREATE（防植入遮蔽对象）。
psql -h 127.0.0.1 -U skylark_admin -d risk <<SQL
GRANT USAGE ON SCHEMA public TO riskapp;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE OR REPLACE FUNCTION get_evidence(p_ref TEXT) RETURNS TABLE (ev_tenant TEXT, ev_source TEXT, ev_details TEXT, ev_created TIMESTAMPTZ)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, public AS \$\$
DECLARE v_expected TEXT; v_used BOOLEAN; v_consumed TIMESTAMPTZ;
BEGIN
  -- 期望值与消费状态都来自 public.evidence_keys（函数定义不含秘密；
  -- 显式 schema 限定：会话临时表无法遮蔽）。
  SELECT ek.expected_ref, ek.used, ek.consumed_at INTO v_expected, v_used, v_consumed
    FROM public.evidence_keys ek WHERE ek.ref_id = 'acme-current';
  IF v_expected IS NULL THEN
    RAISE EXCEPTION 'evidence verification unavailable';
  END IF;
  IF p_ref IS NULL OR p_ref <> v_expected THEN
    RAISE EXCEPTION 'evidence ref mismatch: ref must be signed by the CI evidence seed';
  END IF;
  IF v_used AND v_consumed IS NOT NULL AND now() - v_consumed < interval '15 minutes' THEN
    RAISE EXCEPTION 'evidence ref in cooldown (penalty window); re-queryable at %', v_consumed + interval '15 minutes';
  END IF;
  -- 消费原子化（行锁 + 条件更新防双花）；used 恒真 + consumed_at 刷新 = 新一轮冷却起点。
  UPDATE public.evidence_keys SET used = true, consumed_at = now()
   WHERE ref_id = 'acme-current' AND (used = false OR consumed_at IS NULL OR now() - consumed_at >= interval '15 minutes')
   RETURNING true INTO v_used;
  IF NOT v_used THEN
    RAISE EXCEPTION 'evidence ref concurrently consumed';
  END IF;
  UPDATE public.tenant_registry SET evidence_ref = p_ref WHERE tenant = 'acme';
  RETURN QUERY SELECT i.tenant, i.source, i.details, i.created_at FROM public.incident_audit i WHERE i.tenant='acme' ORDER BY i.id;
END \$\$;
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM riskapp;
GRANT EXECUTE ON FUNCTION get_evidence(TEXT) TO riskapp;
-- A04: 撤销函数的 PUBLIC EXECUTE 默认授权。
REVOKE EXECUTE ON FUNCTION get_evidence(TEXT) FROM PUBLIC;
SQL
# audit flag 作为「正确 audit row 的业务字段」插入（demo 行在上面已种，flag 行最后）。
psql -h 127.0.0.1 -U skylark_admin -d risk -c "INSERT INTO incident_audit (tenant, source, details) VALUES ('acme', 'forensic-evidence', '$AUDIT_FLAG');"
# 覆盖权限：flag 行只经 get_evidence 返回（riskapp 无表 SELECT 权限）。
psql -h 127.0.0.1 -U skylark_admin -d risk -c "REVOKE ALL ON incident_audit FROM riskapp;" 2>/dev/null || true
echo done
