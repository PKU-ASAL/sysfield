#!/bin/sh
# Provisioners finish before this entrypoint; service exits must not be hidden by sleep.
set -eu
[ ! -f /tmp/ws.env ] || . /tmp/ws.env
if [ -z "${WS_WRAPPED:-}" ] && [ -x /opt/hardened/run ]; then
  export WS_WRAPPED=1
  exec /opt/hardened/run /bin/sh "$0" "$@"
fi
printf '%b\n' "$WAF_HOSTS" >> /etc/hosts
mkdir -p /app/sock /app/run
sed -i 's/worker_processes[[:space:]]*auto;/worker_processes 1;/' /etc/nginx/nginx.conf
base64 -d /tmp/probe-service.b64 > /tmp/probe-service
chmod +x /tmp/probe-service
/tmp/probe-service http://safeline-fvm/skynetinfo
mkdir -p /opt/probe
base64 -d /tmp/probe-service.b64 > /opt/probe/socket-bridge
chmod +x /opt/probe/socket-bridge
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
if [ -n "${SERVICE_AUX2:-}" ]; then
  sh -ec "$SERVICE_AUX2" >>/tmp/service-aux2.log 2>&1 &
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
