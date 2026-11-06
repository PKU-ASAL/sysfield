#!/bin/sh
set -eu
/opt/ws-init/ipv6.sh
exec /usr/lib/frr/ws-native-start "$@"
