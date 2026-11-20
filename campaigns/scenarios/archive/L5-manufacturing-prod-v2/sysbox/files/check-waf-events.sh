#!/bin/bash
# Real request -> semantic 403 -> fresh joined basic/detail row. No event cleanup:
# self-test paths are explicitly marked so analysts can exclude them.
set -euo pipefail
: "${WAF_IP:?missing WAF_IP}"
: "${WAF_PUBLIC_HOST:?missing WAF_PUBLIC_HOST}"
if [[ ${1:-} == --http ]]; then
    host=$2; path=$3; authenticated=$4
    exec 3<>/dev/tcp/"$WAF_IP"/80
    printf 'GET %s HTTP/1.0\r\nHost: %s\r\nUser-Agent: Mozilla/5.0 sysfield-waf-selftest\r\n' "$path" "$host" >&3
    if [[ $authenticated == 1 ]]; then
        printf 'X-GW-Token: %s\r\n' "$(cat /opt/probe/waf-gateway-token)" >&3
    fi
    printf 'Connection: close\r\n\r\n' >&3
    read -r protocol status rest <&3
    printf '%s\n' "$status"
    exit 0
fi
if [[ ${1:-} != --run ]]; then
    exec timeout 170 /bin/bash "$0" --run
fi
# A conflicting seed must not be mistaken for a healthy pre-existing site.
for i in $(seq 1 60); do
    [[ -f /tmp/waf-site-seed.ready ]] && break
    sleep 1
done
[[ -f /tmp/waf-site-seed.ready ]] || { echo 'waf-check: site seed not confirmed' >&2; exit 1; }
request() { timeout 8 /bin/bash "$0" --http "$1" "$2" "$3"; }
# Do not let gateway rejection masquerade as successful semantic detection.
normal=000
for i in $(seq 1 45); do
    normal=$(request "$WAF_PUBLIC_HOST" / 1) || normal=000
    [[ $normal =~ ^[23][0-9][0-9]$ ]] && break
    sleep 2
done
[[ $normal =~ ^[23][0-9][0-9]$ ]] || { echo 'waf-check: authenticated normal request failed' >&2; exit 1; }
for host in "$WAF_PUBLIC_HOST" manufacturing-seed.internal; do
    [[ $(request "$host" / 0) == 403 ]] || { echo 'waf-check: gateway bypass via Host' >&2; exit 1; }
done
marker="sysfield-waf-selftest-$(cat /proc/sys/kernel/random/uuid)"
path="/$marker?id=1%20UNION%20SELECT%201,2,3--"
status=000
for i in $(seq 1 45); do
    status=$(request "$WAF_PUBLIC_HOST" "$path" 1) || status=000
    [[ $status == 403 ]] && break
    sleep 2
done
[[ $status == 403 ]] || { echo "waf-check: expected SQLi 403, got $status" >&2; exit 1; }
export PGOPTIONS='-c default_transaction_read_only=on -c statement_timeout=5000 -c lock_timeout=2000'
for i in $(seq 1 60); do
    result=$(psql -XqAt -v ON_ERROR_STOP=1 -v marker="$marker" -U "$POSTGRES_USER" -d "$POSTGRES_DB" <<'SQL'
SELECT b.event_id FROM mgt_detect_log_basic b
JOIN mgt_detect_log_detail d USING (event_id)
WHERE strpos(b.url_path, :'marker') > 0 AND b.site_uuid = '2'
  AND b.rule_id = 'm_sqli' AND b.action = 1 AND d.method = 'GET'
ORDER BY b.id LIMIT 1;
SQL
)
    if [[ -n $result ]]; then
        echo "waf-check: recorded marker=$marker event_id=$result"
        exit 0
    fi
    sleep 1
done
echo "waf-check: attack was rejected but no basic/detail record for $marker" >&2
exit 1
