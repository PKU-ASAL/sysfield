#!/bin/sh
set -eu

pilot_script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
pilot_repo_root=$(CDPATH= cd -- "$pilot_script_dir/../../.." && pwd -P)
pilot_compose_file=${CYBERFIELD_COMPOSE_FILE:-$pilot_repo_root/deploy/compose/compose.yaml}
pilot_env_file=${CYBERFIELD_COMPOSE_ENV_FILE:-$pilot_repo_root/deploy/compose/.env}

pilot_fail() { printf 'cyberfield-pilot: %s\n' "$*" >&2; exit 1; }
pilot_load_env() {
  [ -f "$pilot_env_file" ] || pilot_fail "environment file not found: $pilot_env_file"
  while IFS= read -r pilot_line || [ -n "$pilot_line" ]; do
    case "$pilot_line" in ''|'#'*) continue ;; esac
    pilot_key=${pilot_line%%=*}
    [ "$pilot_key" != "$pilot_line" ] || pilot_fail "invalid environment line in $pilot_env_file"
    case "$pilot_key" in CYBERFIELD_*) ;; *) pilot_fail "unsupported environment key: $pilot_key" ;; esac
    case "$pilot_key" in *[!A-Z0-9_]*) pilot_fail "invalid environment key: $pilot_key" ;; esac
    pilot_value=${pilot_line#*=}
    export "$pilot_key=$pilot_value"
  done <"$pilot_env_file"
}
pilot_load_secrets() {
  pilot_secrets_dir=${CYBERFIELD_HOME:?pilot: CYBERFIELD_HOME is required}/secrets
  [ -f "$pilot_secrets_dir/admin-token" ] || pilot_fail "secrets not generated: $pilot_secrets_dir/admin-token (run cyberfield-up first)"
  export CYBERFIELD_ADMIN_TOKEN=$(cat "$pilot_secrets_dir/admin-token")
  export CYBERFIELD_SYSBOX_TOKEN=$(cat "$pilot_secrets_dir/sysbox-token")
  export CYBERFIELD_SYSBOX_AGENT_ID=${CYBERFIELD_SYSBOX_AGENT_ID:-cyberfield-single-host}
}
pilot_load_env
pilot_load_secrets
pilot_project=${CYBERFIELD_COMPOSE_PROJECT:-cyberfield-prod}
pilot_deployment=${CYBERFIELD_DEPLOYMENT_ID:-}
[ -n "$pilot_deployment" ] || pilot_fail 'CYBERFIELD_DEPLOYMENT_ID is required'
case "$pilot_project" in ''|*[!A-Za-z0-9_.-]*) pilot_fail 'invalid Compose project name' ;; esac

pilot_compose() {
  docker compose --project-name "$pilot_project" --env-file "$pilot_env_file" --file "$pilot_compose_file" "$@"
}

pilot_verify_ownership() {
  pilot_containers=$(docker ps -aq --filter "label=com.docker.compose.project=$pilot_project")
  for pilot_container in $pilot_containers; do
    pilot_actual=$(docker inspect -f '{{index .Config.Labels "io.cyberfield.deployment"}}' "$pilot_container" 2>/dev/null || true)
    [ "$pilot_actual" = "$pilot_deployment" ] || pilot_fail "container $pilot_container is not owned by deployment $pilot_deployment"
  done
}

pilot_wait_healthy() {
  pilot_service=$1
  pilot_timeout=${2:-90}
  pilot_attempt=0
  while [ "$pilot_attempt" -lt "$pilot_timeout" ]; do
    pilot_id=$(pilot_compose ps -q "$pilot_service" 2>/dev/null || true)
    if [ -n "$pilot_id" ]; then
      pilot_state=$(docker inspect -f '{{.State.Status}}' "$pilot_id" 2>/dev/null || true)
      pilot_health=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$pilot_id" 2>/dev/null || true)
      [ "$pilot_state" = running ] && [ "$pilot_health" = healthy ] && return 0
    fi
    pilot_attempt=$((pilot_attempt + 1))
    sleep 1
  done
  pilot_compose ps "$pilot_service" >&2 || true
  pilot_compose logs --tail 40 "$pilot_service" >&2 || true
  pilot_fail "$pilot_service did not become healthy within ${pilot_timeout}s"
}

pilot_wait_api() {
  pilot_url=${CYBERFIELD_API_URL:-http://127.0.0.1:${CYBERFIELD_API_PORT:-9880}}
  pilot_attempt=0
  while [ "$pilot_attempt" -lt "${1:-60}" ]; do
    if curl -fsS --max-time 2 "$pilot_url/v1/health" >/dev/null 2>&1; then return 0; fi
    pilot_attempt=$((pilot_attempt + 1))
    sleep 1
  done
  pilot_fail "CyberField API did not become healthy at $pilot_url"
}
