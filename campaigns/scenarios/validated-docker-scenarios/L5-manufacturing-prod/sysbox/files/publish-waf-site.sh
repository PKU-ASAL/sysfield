#!/bin/sh
# One-time startup publication after the asynchronous native-PG seed.
# SQL insertion alone does not refresh the live MGT/FVM policy cache.
set -eu
ready=/app/data/sysfield-waf-site2.ready
if [ "${1:-}" != --publish ]; then
    timeout 480 /bin/sh "$0" --publish
    # A required supervisor auxiliary must stay alive after successful setup.
    while :; do sleep 3600; done
fi
[ ! -f "$ready" ] || exit 0
mkdir -p /app/data
umask 077
log=/tmp/waf-site-publish.log
# v3: vendor CLI also AutoMigrates. Serialize it after the HTTP server has
# completed its own migrations; concurrent startup can race pg_class indexes.
/tmp/probe-service -wait 120s http://127.0.0.1:8000/api/open/health
/tmp/probe-service -tcp -wait 120s safeline-detector:8001
for i in $(seq 1 90); do
    # This vendor CLI reads the current DB and renders TCD configuration. Its
    # pinned-version success line is our seed barrier; no guessed sleep window.
    if timeout 35 /app/mgt gen-tengine-website > "$log" 2>&1 &&
       grep -Fq 'restore website (id: 2, domain: [manufacturing-seed.internal], port: [80]) success' "$log"; then
        # Default semantics is the scenario's initial policy. This command
        # rebuilds and pushes FSL using the now-present site. Never rerun after
        # successful setup, so a later service restart preserves operator modes.
        # This vendor CLI may print [ERROR] but still exit 0. Do not treat
        # that as publication success; retry within the outer 480s deadline.
        if timeout 35 /app/mgt semantics default m_sqli >> "$log" 2>&1 &&
           ! grep -Eq '\[ERROR\]|failed to set semantics mode|compile and push fsl error' "$log"; then
            touch "$ready"
            echo 'waf-site: site 2 policy published'
            exit 0
        fi
    fi
    sleep 2
done
echo 'waf-site: seed/publication barrier timed out; see /tmp/waf-site-publish.log' >&2
exit 1
