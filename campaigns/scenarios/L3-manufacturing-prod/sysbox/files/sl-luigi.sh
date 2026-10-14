#!/bin/sh
# Provisioners finish before this entrypoint; service exits must not be hidden by sleep.
set -eu
[ ! -f /tmp/ws.env ] || . /tmp/ws.env
if [ -z "${WS_WRAPPED:-}" ] && [ -x /opt/hardened/run ]; then
  export WS_WRAPPED=1
  exec /opt/hardened/run /bin/sh "$0" "$@"
fi
printf '%b\n' "$WAF_HOSTS" >> /etc/hosts
base64 -d /tmp/probe-service.b64 > /tmp/probe-service
chmod +x /tmp/probe-service
/tmp/probe-service http://safeline-mgt:8000/api/open/health
: "${SERVICE_CMD:?missing SERVICE_CMD}"
pids=""
stop() { for pid in $pids; do kill "$pid" 2>/dev/null || true; done; }
trap stop EXIT HUP INT TERM
sh -ec "$SERVICE_CMD" >>/tmp/service-main.log 2>&1 &
pids="$!"
if [ -n "${SERVICE_AUX:-}" ]; then
  sh -ec "$SERVICE_AUX" >>/tmp/service-aux.log 2>&1 &
  pids="$pids $!"
fi
while :; do
  for pid in $pids; do
    if ! kill -0 "$pid" 2>/dev/null; then
      echo "service exited on ${NODE_NAME:-node}" >&2
      exit 1
    fi
  done
  sleep 2
done
