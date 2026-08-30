#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/../../.." && pwd -P)
env_file=${CYBERFIELD_COMPOSE_ENV_FILE:-$repo_root/deploy/compose/.env}

while IFS= read -r line || [ -n "$line" ]; do
  case "$line" in ''|'#'*) continue ;; esac
  key=${line%%=*}
  value=${line#*=}
  case "$key" in CYBERFIELD_*) export "$key=$value" ;; esac
done <"$env_file"

secrets_dir=${CYBERFIELD_HOME}/secrets
export CYBERFIELD_ADMIN_TOKEN=$(cat "$secrets_dir/admin-token")
export CYBERFIELD_SYSBOX_TOKEN=$(cat "$secrets_dir/sysbox-token")
export CYBERFIELD_SYSBOX_AGENT_ID=${CYBERFIELD_SYSBOX_AGENT_ID:-cyberfield-single-host}

export CYBERFIELD_HETEROGENEOUS_E2E=1
exec go test ./tests/e2e -run TestHeterogeneousSysboxPublicAPILifecycle -count=1 -v -timeout "${CYBERFIELD_HETEROGENEOUS_E2E_TIMEOUT:-15m}"
