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
# Wait for SIGCHLD; any required service exit stops its siblings immediately.
export SERVICE_CMD SERVICE_AUX SERVICE_AUX2
exec /opt/ws-runtime/runtime supervise
