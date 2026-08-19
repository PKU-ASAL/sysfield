#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
. "$script_dir/common.sh"

pilot_verify_ownership
printf '%s\n' '=== CyberField pilot services ==='
pilot_compose ps
printf '%s\n' '=== API health ==='
pilot_url=${CYBERFIELD_API_URL:-http://127.0.0.1:${CYBERFIELD_API_PORT:-9880}}
if curl -fsS --max-time 3 "$pilot_url/v1/health"; then printf '\n'; else printf '%s\n' 'unavailable'; fi
printf '%s\n' '=== River backlog ==='
pilot_compose exec -T postgres psql -U cyberfield -d cyberfield -Atqc \
  "SELECT state, count(*) FROM river_job GROUP BY state ORDER BY state;" 2>/dev/null || printf '%s\n' 'unavailable'
