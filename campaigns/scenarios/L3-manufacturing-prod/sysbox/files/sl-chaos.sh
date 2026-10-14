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
