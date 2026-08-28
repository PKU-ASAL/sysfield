#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
. "$script_dir/common.sh"

pilot_verify_ownership
for pilot_service in sysbox-api sysbox-agent cyberfield-api cyberfield-worker ingress-agent; do
  printf 'cyberfield-pilot: restarting %s\n' "$pilot_service"
  pilot_compose restart "$pilot_service" >/dev/null
  pilot_wait_healthy "$pilot_service" 120
  [ "$pilot_service" = cyberfield-api ] && pilot_wait_api 60
done

pilot_wait_healthy postgres 60
pilot_wait_api 60
printf '%s\n' 'cyberfield-pilot: Sysbox API/Agent and CyberField API/Worker/Ingress Agent restart recovery passed'
