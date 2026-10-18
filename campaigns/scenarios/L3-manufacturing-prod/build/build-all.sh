#!/bin/sh
set -eu
DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT=$(CDPATH= cd -- "$DIR/../../../.." && pwd)
exec python3 "$ROOT/scripts/scenario_images.py" "$DIR/.." --manifest build/images.source.json
