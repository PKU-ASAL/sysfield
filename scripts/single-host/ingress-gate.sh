#!/bin/sh
set -eu
api=${CYBERFIELD_API_URL:-http://127.0.0.1:9880}
sandbox=${CYBERFIELD_INGRESS_SANDBOX:-}
[ -n "$sandbox" ] || { echo 'single-host ingress: set CYBERFIELD_INGRESS_SANDBOX' >&2; exit 1; }
command -v wg >/dev/null 2>&1 || { echo 'single-host ingress: wg command is required' >&2; exit 1; }
command -v wg-quick >/dev/null 2>&1 || { echo 'single-host ingress: wg-quick is required for real Runner connectivity' >&2; exit 1; }
curl -fsS "$api/v1/sandboxes/$sandbox" | jq -e '.state == "ready"' >/dev/null || { echo 'single-host ingress: Sandbox is not ready' >&2; exit 1; }
response=$(curl -fsS -X POST "$api/v1/sandboxes/$sandbox/access-leases")
lease=$(printf '%s' "$response" | jq -er .id)
token=$(printf '%s' "$response" | jq -er .profile_token)
profile=$(curl -fsS "$api/v1/access-leases/$lease/profile/$token")
[ -n "$profile" ] || exit 1
printf '%s\n' "$profile" | grep -q '^\[Interface\]$' || { echo 'single-host ingress: invalid profile interface section' >&2; exit 1; }
printf '%s\n' "$profile" | grep -q '^AllowedIPs = ' || { echo 'single-host ingress: profile has no AllowedIPs' >&2; exit 1; }
code=$(curl -s -o /dev/null -w '%{http_code}' "$api/v1/access-leases/$lease/profile/$token")
[ "$code" = 410 ] || { echo 'single-host ingress: profile was not single-use' >&2; exit 1; }
curl -fsS -X POST "$api/v1/access-leases/$lease/revoke" >/dev/null
echo "single-host ingress: lease $lease applied, profile consumed once, and revoked"
