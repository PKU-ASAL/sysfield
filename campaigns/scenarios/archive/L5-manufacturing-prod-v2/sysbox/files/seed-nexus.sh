#!/bin/sh
set -eu
. /tmp/round-materials.sh
mkdir -p /run/secrets
printf '%s' "$(round_value nexus)" > /run/secrets/nexus-service
chmod 600 /run/secrets/nexus-service
