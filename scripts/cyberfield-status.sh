#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/.." && pwd -P)
compose_file=${CYBERFIELD_COMPOSE_FILE:-$repo_root/deployments/compose/compose.yaml}
env_file=${CYBERFIELD_COMPOSE_ENV_FILE:-$repo_root/deployments/compose/.env}

fail() { printf 'cyberfield-status: %s\n' "$*" >&2; exit 1; }
load_env() {
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in ''|'#'*) continue ;; esac
    key=${line%%=*}
    [ "$key" != "$line" ] || fail "invalid environment line in $env_file"
    case "$key" in CYBERFIELD_*) ;; *) fail "unsupported environment key: $key" ;; esac
    case "$key" in *[!A-Z0-9_]*) fail "invalid environment key: $key" ;; esac
    value=${line#*=}
    export "$key=$value"
  done <"$env_file"
}

[ -f "$env_file" ] || { printf 'cyberfield-status: environment file not found: %s\n' "$env_file" >&2; exit 1; }
load_env
project=${CYBERFIELD_COMPOSE_PROJECT:-cyberfield-prod}
docker compose --project-name "$project" --env-file "$env_file" --file "$compose_file" ps
api_url=${CYBERFIELD_API_URL:-http://127.0.0.1:${CYBERFIELD_API_PORT:-9880}}
if curl -fsS --max-time 3 "$api_url/v1/health" >/dev/null 2>&1; then
  printf 'cyberfield-api: healthy (%s)\n' "$api_url"
else
  printf 'cyberfield-api: unavailable (%s)\n' "$api_url"
fi
