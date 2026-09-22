#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
: "${ENV_FILE:=$ROOT/.env}"
: "${PROJECT:=cyberfield}"
exec docker compose --project-name "$PROJECT" --env-file "$ENV_FILE" -f "$ROOT/compose.yaml" up -d --no-build --pull never --wait --wait-timeout 180
