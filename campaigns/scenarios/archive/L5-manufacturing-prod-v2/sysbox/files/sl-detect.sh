#!/bin/sh
# Provisioners finish before this entrypoint; service exits must not be hidden by sleep.
set -eu
[ ! -f /tmp/ws.env ] || . /tmp/ws.env
if [ -z "${WS_WRAPPED:-}" ] && [ -x /opt/hardened/run ]; then
  export WS_WRAPPED=1
  exec /opt/hardened/run /bin/sh "$0" "$@"
fi
mkdir -p /resources/detector
cat > /resources/detector/detector.yml <<'EOF'
bind_addr: 0.0.0.0
listen_port: 8000
web_log: http://safeline-luigi/api/log/envelop
# Attack events use web_log -> Luigi, not this legacy ACL-report endpoint.
# The pinned MGT does not serve POST /api/ACLRuleExecutionLogAPI (404).
# Leave legacy reporting disabled; its one startup warning is not event loss.
mgt_server_addr: ""
EOF
printf '%b\n' "$WAF_HOSTS" >> /etc/hosts
: "${SERVICE_CMD:?missing SERVICE_CMD}"
# Wait for SIGCHLD; any required service exit stops its siblings immediately.
export SERVICE_CMD SERVICE_AUX SERVICE_AUX2
exec /opt/ws-runtime/runtime supervise
