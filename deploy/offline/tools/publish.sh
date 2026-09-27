#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
: "${ENV_FILE:=$ROOT/.env}"
case "$ENV_FILE" in
  /*) ;;
  *) ENV_FILE="$ROOT/$ENV_FILE" ;;
esac
if [ -f "$ENV_FILE" ]; then
  set -a
  . "$ENV_FILE"
  set +a
fi
: "${API_URL:=${CYBERFIELD_AUTH_ORIGIN:-http://127.0.0.1:39880}}"
if [ -n "${COOKIE_FILE:-}" ]; then
  exec python3 "$ROOT/tools/publish_scenarios.py" --api-url "$API_URL" --scenario-root "$ROOT/scenarios" --cookie-file "$COOKIE_FILE"
fi
exec python3 "$ROOT/tools/publish_scenarios.py" --api-url "$API_URL" --scenario-root "$ROOT/scenarios"
