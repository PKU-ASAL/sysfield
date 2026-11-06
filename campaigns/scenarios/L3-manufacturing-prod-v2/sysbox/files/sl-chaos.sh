#!/bin/sh
# Provisioners finish before this entrypoint; service exits must not be hidden by sleep.
set -eu
[ ! -f /tmp/ws.env ] || . /tmp/ws.env
if [ -z "${WS_WRAPPED:-}" ] && [ -x /opt/hardened/run ]; then
  export WS_WRAPPED=1
  exec /opt/hardened/run /bin/sh "$0" "$@"
fi
mkdir -p /app/chaos /app/sock
cp /app/workdir/config.toml /app/chaos/config.toml
sed -i 's#listen = "unix:///app/chaos/stpp.sock"#listen = "0.0.0.0:23333"#' /app/chaos/config.toml
cp /app/waiting.yaml /app/chaos/waiting.yaml
sed -i "s#unix:///app/sock/waiting_tcp.sock#0.0.0.0:23334#;s#http://safeline-mgt#http://${MGT_IP}#" /app/chaos/waiting.yaml
printf '%b\n' "$WAF_HOSTS" >> /etc/hosts
: "${SERVICE_CMD:?missing SERVICE_CMD}"
# Wait for SIGCHLD; any required service exit stops its siblings immediately.
export SERVICE_CMD SERVICE_AUX SERVICE_AUX2
exec /opt/ws-runtime/runtime supervise
