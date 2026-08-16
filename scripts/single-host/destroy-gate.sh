#!/bin/sh
set -eu
umask 077

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/../.." && pwd -P)
runtime_root=${CYBERFIELD_SINGLE_HOST_RUNTIME:-$repo_root/data/runtime}
api=${CYBERFIELD_API_URL:-http://127.0.0.1:8080}
sandbox=${CYBERFIELD_DESTROY_SANDBOX:-}

[ -n "$sandbox" ] || { printf '%s\n' 'single-host destroy: set CYBERFIELD_DESTROY_SANDBOX to an explicit Sandbox ID' >&2; exit 1; }
case "$sandbox" in *[!A-Za-z0-9._-]*) printf '%s\n' 'single-host destroy: invalid Sandbox ID' >&2; exit 1;; esac

before=$(curl -fsS "$api/v1/sandboxes/$sandbox")
state=$(printf '%s' "$before" | jq -er .state)
[ "$state" != destroyed ] || { printf 'single-host destroy: Sandbox %s is already destroyed\n' "$sandbox"; exit 0; }
curl -fsS -X POST "$api/v1/sandboxes/$sandbox/destroy" >/dev/null

i=0
while [ "$i" -lt 120 ]; do
  current=$(curl -fsS "$api/v1/sandboxes/$sandbox")
  state=$(printf '%s' "$current" | jq -er .state)
  case "$state" in
    destroyed) printf 'single-host destroy: Sandbox %s destroyed and history retained\n' "$sandbox"; exit 0;;
    destroy_failed) printf '%s\n' 'single-host destroy: destroy_failed; lease must remain reserved' >&2; exit 1;;
  esac
  i=$((i+1)); sleep 1
done
printf '%s\n' 'single-host destroy: timed out waiting for destroyed state' >&2
exit 1
