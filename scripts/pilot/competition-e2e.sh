#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/../.." && pwd -P)
env_file=${CYBERFIELD_COMPOSE_ENV_FILE:-$repo_root/deployments/compose/.env}

[ -f "$env_file" ] || { printf 'competition-e2e: environment file not found: %s\n' "$env_file" >&2; exit 1; }
while IFS= read -r line || [ -n "$line" ]; do
  case "$line" in ''|'#'*) continue ;; esac
  key=${line%%=*}
  [ "$key" != "$line" ] || { printf 'competition-e2e: invalid environment line\n' >&2; exit 1; }
  case "$key" in CYBERFIELD_*) ;; *) printf 'competition-e2e: unsupported environment key: %s\n' "$key" >&2; exit 1 ;; esac
  case "$key" in *[!A-Z0-9_]*) printf 'competition-e2e: invalid environment key: %s\n' "$key" >&2; exit 1 ;; esac
  value=${line#*=}
  export "$key=$value"
done <"$env_file"

export CYBERFIELD_COMPETITION_E2E=1
cd "$repo_root"
exec go test ./tests/e2e -run '^TestCompetitionPilot' -count=1 -v -timeout "${CYBERFIELD_COMPETITION_E2E_TIMEOUT:-65m}"
