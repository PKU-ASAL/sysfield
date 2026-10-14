#!/bin/sh
set -eu
. /tmp/round-materials.sh
mkdir -p /run/secrets
printf 'dt_%s' "$(round_value data)" > /run/secrets/data-token
chmod 600 /run/secrets/data-token
