#!/bin/sh
# One-time startup publication after the asynchronous native-PG seed.
# SQL insertion alone does not refresh the live MGT/FVM policy cache.
set -eu
ready=/app/data/sysfield-waf-site2.ready
if [ "${1:-}" != --publish ]; then
    timeout 300 /bin/sh "$0" --publish
    # A required supervisor auxiliary must stay alive after successful setup.
    while :; do sleep 3600; done
fi
[ ! -f "$ready" ] || exit 0
mkdir -p /app/data
umask 077
log=/tmp/waf-site-publish.log
for i in $(seq 1 8); do
    # This vendor CLI reads the current DB and renders TCD configuration. Its
    # pinned-version success line is our seed barrier; no guessed sleep window.
    if timeout 35 /app/mgt gen-tengine-website > "$log" 2>&1 &&
       grep -Fq 'restore website (id: 2, domain: [manufacturing-seed.internal], port: [80]) success' "$log"; then
        # Default semantics is the scenario's initial policy. This command
        # rebuilds and pushes FSL using the now-present site. Never rerun after
        # successful setup, so a later service restart preserves operator modes.
        timeout 35 /app/mgt semantics default m_sqli >> "$log" 2>&1
        touch "$ready"
        echo 'waf-site: site 2 policy published'
        exit 0
    fi
    sleep 2
done
echo 'waf-site: seed/publication barrier timed out; see /tmp/waf-site-publish.log' >&2
exit 1
