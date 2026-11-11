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
# 攻击事件上报激活开关：缺此配置 detector 不发送 web_log（事件库断链的 detector 侧根因）
mgt_server_addr: safeline-mgt
mgt_server_port: 80
EOF
printf '%b\n' "$WAF_HOSTS" >> /etc/hosts
: "${SERVICE_CMD:?missing SERVICE_CMD}"
# Wait for SIGCHLD; any required service exit stops its siblings immediately.
export SERVICE_CMD SERVICE_AUX SERVICE_AUX2
exec /opt/ws-runtime/runtime supervise
