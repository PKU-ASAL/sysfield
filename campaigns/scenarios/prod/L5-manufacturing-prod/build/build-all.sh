#!/bin/sh
set -eu
DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT=$(CDPATH= cd -- "$DIR/../../../.." && pwd)
# Source-only checkouts intentionally omit generated binaries and credentials.
missing=0
for input in common/hardened backup/sudo-1.9.16p2.tar.gz \
    netwrap/deploy_key netwrap/deploy_key.pub \
    flagd/certs/ca.crt flagd/certs/server.crt flagd/certs/server.key \
    tengine/gw-token; do
    if [ ! -s "$DIR/$input" ]; then
        printf 'Missing local build input: %s\n' "$input" >&2
        missing=1
    fi
done
if [ "$missing" -ne 0 ]; then
    printf 'See build/README.md; no image preparation was started.\n' >&2
    exit 1
fi
exec python3 "$ROOT/scripts/scenario_images.py" "$DIR/.." --manifest build/images.source.json
