#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/.." && pwd -P)
env_file=${CYBERFIELD_COMPOSE_ENV_FILE:-$repo_root/deployments/compose/.env}

fail() { printf 'cyberfield-down: %s\n' "$*" >&2; exit 1; }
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
verify_project_ownership() {
  containers=$(docker ps -aq --filter "label=com.docker.compose.project=$project")
  for container in $containers; do
    actual=$(docker inspect -f '{{index .Config.Labels "io.cyberfield.deployment"}}' "$container" 2>/dev/null || true)
    [ "$actual" = "$deployment_id" ] || fail "Compose project $project contains a container from a different deployment"
  done
}

for command in docker flock mkdir; do
  command -v "$command" >/dev/null 2>&1 || fail "required command not found: $command"
done
[ -f "$env_file" ] || { printf 'cyberfield-down: environment file not found: %s\n' "$env_file" >&2; exit 1; }
load_env
project=${CYBERFIELD_COMPOSE_PROJECT:-cyberfield-prod}
case "$project" in ''|*[!A-Za-z0-9_.-]*) fail 'Compose project must contain only letters, digits, dot, underscore, or hyphen' ;; esac
deployment_id=${CYBERFIELD_DEPLOYMENT_ID:-}
[ -n "$deployment_id" ] || fail 'CYBERFIELD_DEPLOYMENT_ID is required'
lock_directory=$repo_root/data/runtime
mkdir -p "$lock_directory"
exec 9>"$lock_directory/compose-$project.lock"
flock -x 9
verify_project_ownership
if [ -n "$containers" ]; then
  docker stop $containers >/dev/null
  docker rm $containers >/dev/null
fi
printf 'cyberfield-down: removed deployment containers for project %s; named volumes and project network were retained\n' "$project"
