#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
case "${1:-}" in
  platform) docker load --input "$ROOT/images/platform.tar" ;;
  scenarios) docker load --input "$ROOT/images/scenarios.tar" ;;
  all) docker load --input "$ROOT/images/platform.tar"; docker load --input "$ROOT/images/scenarios.tar" ;;
  *) echo 'usage: load.sh platform|scenarios|all' >&2; exit 2 ;;
esac
