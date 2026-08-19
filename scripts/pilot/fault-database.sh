#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
. "$script_dir/common.sh"

duration=${1:-5}
case "$duration" in ''|*[!0-9]*) pilot_fail 'database outage duration must be an integer number of seconds' ;; esac
[ "$duration" -ge 1 ] && [ "$duration" -le 60 ] || pilot_fail 'database outage duration must be between 1 and 60 seconds'
pilot_verify_ownership
pilot_wait_healthy postgres 60
db_stopped=0
restore_database() {
  if [ "$db_stopped" -eq 1 ]; then
    pilot_compose start postgres >/dev/null || true
    db_stopped=0
  fi
}
trap restore_database EXIT INT TERM

printf 'cyberfield-pilot: stopping PostgreSQL for %ss\n' "$duration"
pilot_compose stop postgres >/dev/null
db_stopped=1
unready=0
pilot_url=${CYBERFIELD_API_URL:-http://127.0.0.1:${CYBERFIELD_API_PORT:-9880}}
attempt=0
while [ "$attempt" -lt 30 ]; do
  if ! curl -fsS --max-time 2 "$pilot_url/v1/health" >/dev/null 2>&1; then unready=1; break; fi
  attempt=$((attempt + 1))
  sleep 1
done
[ "$unready" -eq 1 ] || pilot_fail 'API remained ready during the PostgreSQL outage'
sleep "$duration"
pilot_compose start postgres >/dev/null
db_stopped=0
pilot_wait_healthy postgres 90
pilot_wait_healthy cyberfield-api 90
pilot_wait_healthy cyberfield-worker 90
pilot_wait_healthy ingress-agent 90
pilot_wait_api 60
pilot_compose exec -T postgres psql -U cyberfield -d cyberfield -Atqc 'SELECT 1' >/dev/null
printf '%s\n' 'cyberfield-pilot: PostgreSQL disconnect recovery passed'
