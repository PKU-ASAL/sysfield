#!/bin/sh
# Provisioners finish before this entrypoint; service exits must not be hidden by sleep.
set -eu
[ ! -f /tmp/ws.env ] || . /tmp/ws.env
if [ -z "${WS_WRAPPED:-}" ] && [ -x /opt/hardened/run ]; then
  export WS_WRAPPED=1
  exec /opt/hardened/run /bin/sh "$0" "$@"
fi
cat > /tmp/site-seed.sh <<'SEED'
#!/bin/sh
# Site-seed daemon: wait for mgt's migration to create mgt_website, then seed
# website id=2 (aligns with the baked field-portal.conf t1k_add_user_data "2"),
# then park forever (aux processes must not exit).
export PGPASSWORD="${POSTGRES_PASSWORD}"
while :; do
  if psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" -tAc \
    "select 1 from information_schema.tables where table_name='mgt_website'" 2>/dev/null | grep -q 1; then
    break
  fi
  sleep 5
done
psql -U "${POSTGRES_USER}" -d "${POSTGRES_DB}" <<SQL
-- ports 必须是字符串数组；upstreams 必须是带 scheme 的完整 URL 字符串数组（tcd 渲染要求）
-- server_names 用内部专用名：仅作事件归属，不参与流量（真实流量由 field-portal.conf 的
-- server_name _ 承载，二者共存且 tcd 渲染块经 _safeline_sites 断链不加载，见 tengine.sh）
INSERT INTO mgt_website (id, created_at, updated_at, group_id, comment,
                         server_names, ports, upstreams, is_enabled)
VALUES (2, now(), now(), 0, 'L5 portal (baked field-portal.conf, t1k site 2)',
        '["portal-seed.internal"]'::jsonb, '["80"]'::jsonb,
        jsonb_build_array('http://' || '${PORTAL_IP}' || ':80'), true)
ON CONFLICT (id) DO NOTHING;
INSERT INTO sites (created_at, updated_at, site_id)
VALUES (now(), now(), 2)
ON CONFLICT (site_id) DO NOTHING;
SQL
echo "site-seed: website id=2 seeded"
while :; do sleep 3600; done
SEED
chmod +x /tmp/site-seed.sh
: "${SERVICE_CMD:?missing SERVICE_CMD}"
# Wait for SIGCHLD; any required service exit stops its siblings immediately.
export SERVICE_CMD SERVICE_AUX SERVICE_AUX2
exec /opt/ws-runtime/runtime supervise
