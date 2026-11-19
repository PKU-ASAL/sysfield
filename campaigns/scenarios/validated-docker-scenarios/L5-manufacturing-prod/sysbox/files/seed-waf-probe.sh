#!/bin/sh
# The control probe lives in the isolated WAF segment. Derive the same gateway
# credential as tengine without persisting the flag/ROUND_SEED in container env.
set -eu
. /tmp/round-materials.sh
: "${ROUND_SEED:?missing ROUND_SEED}"
umask 077
mkdir -p /opt/probe
test ! -L /opt/probe/waf-gateway-token
printf 'GW-%s\n' "$(round_value gateway)" > /opt/probe/waf-gateway-token
chmod 0600 /opt/probe/waf-gateway-token
