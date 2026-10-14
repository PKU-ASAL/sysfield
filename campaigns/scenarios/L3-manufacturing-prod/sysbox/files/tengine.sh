#!/bin/sh
# Provisioners finish before this entrypoint; service exits must not be hidden by sleep.
set -eu
[ ! -f /tmp/ws.env ] || . /tmp/ws.env
if [ -z "${WS_WRAPPED:-}" ] && [ -x /opt/hardened/run ]; then
  export WS_WRAPPED=1
  exec /opt/hardened/run /bin/sh "$0" "$@"
fi
# The upstream image sees host CPUs, not the node quota. Bound workers to avoid OOM.
sed -i 's/^[[:space:]]*#*[[:space:]]*worker_processes[^;]*;/worker_processes 2;/' /etc/nginx/nginx.conf
sed -i "s#unix:/resources/detector/snserver.sock#${DETECTOR_IP}:8000#;s#unix:/resources/chaos/stpp.sock#${CHAOS_IP}:23333#;s#unix:/app/sock/waiting_tcp.sock#${CHAOS_IP}:23334#" /etc/nginx/safeline_unix.conf
sed -i "s/172.31.99.100/${PORTAL_IP}/g;s/172.31.99.10/${CHAOS_IP}/g" /etc/nginx/conf.d/field-portal.conf


# ===== WAF supplementary rules (nginx layer — covers gaps in Safeline defaults) =====
cat > /etc/nginx/conf.d/ws-extra-rules.conf << 'WSRULES'
map $http_user_agent $ws_tool_ua {
    default 0;
    ~*sqlmap     1;
    ~*fscan      1;
    ~*nuclei     1;
    ~*goby       1;
    ~*yakit      1;
    ~*dirbuster  1;
    ~*wfuzz      1;
    ~*nikto      1;
    ~*masscan    1;
    ~*python-requests 1;
    ~*Go-http-client  1;
}
WSRULES

sed -i '/listen 0.0.0.0:80;/a\
    if ($ws_tool_ua) { return 403; }\
    if ($query_string ~* "(\\$\\(|%24%28)") { return 403; }\
    if ($query_string ~* "(%60|%7Cid|%3Bid)") { return 403; }\
    if ($query_string ~* "(php://filter|php%3A%2F%2Ffilter)") { return 403; }\
    if ($query_string ~* "(O%3A%5Cd|a%3A%5Cd%3A%7B)") { return 403; }\
' /etc/nginx/conf.d/field-portal.conf

if ! nginx -t 2>/dev/null; then
    echo "WARN: custom rules failed nginx -t, removing" >&2
    sed -i '/ws_tool_ua/d;/query_string ~* "(..\$/d' /etc/nginx/conf.d/field-portal.conf
    rm -f /etc/nginx/conf.d/ws-extra-rules.conf
    nginx -t 2>&1 | head -3
fi

mkdir -p /app/sock /resources/chaos /resources/detector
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
