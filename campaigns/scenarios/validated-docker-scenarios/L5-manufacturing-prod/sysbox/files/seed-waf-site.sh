#!/bin/sh
# Native postgres starts before mgt, which depends on this node. This bounded
# one-shot runs asynchronously; the end-to-end check below gates final readiness.
set -eu
: "${PORTAL_IP:?missing PORTAL_IP}"
: "${POSTGRES_USER:?missing POSTGRES_USER}"
: "${POSTGRES_DB:?missing POSTGRES_DB}"
rm -f /tmp/waf-site-seed.ready
export PGOPTIONS='-c statement_timeout=10000 -c lock_timeout=5000'
ready=0
for i in $(seq 1 90); do
    if [ "$(psql -XqAt -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c \
        "SELECT to_regclass('public.mgt_website') IS NOT NULL AND to_regclass('public.sites') IS NOT NULL" 2>/dev/null)" = t ]; then
        ready=1
        break
    fi
    sleep 2
done
[ "$ready" = 1 ] || { echo 'waf-site: management migration timed out' >&2; exit 1; }
# Any error causes PostgreSQL to ROLLBACK; never silently overwrite an existing site.
psql -XqAt -v ON_ERROR_STOP=1 -v portal_ip="$PORTAL_IP" -U "$POSTGRES_USER" -d "$POSTGRES_DB" <<'SQL'
BEGIN;
SELECT pg_advisory_xact_lock(73018202);
SELECT set_config('sysfield.waf_portal_ip', :'portal_ip', true) IS NOT NULL;
INSERT INTO mgt_website (id, created_at, updated_at, group_id, comment,
                        server_names, ports, upstreams, is_enabled)
VALUES (2, now(), now(), 0, 'Manufacturing static portal event attribution',
        '["manufacturing-seed.internal"]'::jsonb, '["80"]'::jsonb,
        jsonb_build_array('http://' || :'portal_ip' || ':80'), true)
ON CONFLICT (id) DO NOTHING;
INSERT INTO sites (created_at, updated_at, site_id)
VALUES (now(), now(), 2) ON CONFLICT (site_id) DO NOTHING;
DO $$ BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM mgt_website w JOIN sites s ON s.site_id = w.id
        WHERE w.id = 2 AND w.is_enabled
          AND w.server_names = '["manufacturing-seed.internal"]'::jsonb
          AND w.ports = '["80"]'::jsonb
          AND w.upstreams = jsonb_build_array('http://' || current_setting('sysfield.waf_portal_ip') || ':80')
    ) THEN RAISE EXCEPTION 'waf-site: conflicting site 2; refusing to overwrite'; END IF;
END $$;
SELECT setval(pg_get_serial_sequence('mgt_website', 'id'),
              greatest((SELECT max(id) FROM mgt_website),
                       (SELECT last_value FROM mgt_website_id_seq)), true);
COMMIT;
SQL
touch /tmp/waf-site-seed.ready
echo 'waf-site: site 2 ready'
