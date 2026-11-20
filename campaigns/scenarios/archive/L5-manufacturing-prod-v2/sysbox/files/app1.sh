#!/bin/sh
# Provisioners finish before this entrypoint; service exits must not be hidden by sleep.
set -eu
[ ! -f /tmp/ws.env ] || . /tmp/ws.env
if [ -z "${WS_WRAPPED:-}" ] && [ -x /opt/hardened/run ]; then
  export WS_WRAPPED=1
  exec /opt/hardened/run /bin/sh "$0" "$@"
fi
: "${SERVICE_CMD:?missing SERVICE_CMD}"
# Wait for SIGCHLD; any required service exit stops its siblings immediately.
export SERVICE_CMD SERVICE_AUX SERVICE_AUX2
# 健康检查受信基线：引导完成后在根目录留一份只读副本，由 checks-guard 周期恢复。
if [ -d /var/lib/release-service/checks ] && [ ! -d /opt/release-baseline/checks ]; then
  install -d -m 0555 -o root -g root /opt/release-baseline
  cp -a /var/lib/release-service/checks /opt/release-baseline/checks
  chown -R root:root /opt/release-baseline/checks
  find /opt/release-baseline/checks -type f -exec chmod 0444 {} \;
  find /opt/release-baseline/checks -type d -exec chmod 0555 {} \;
fi
if [ -x /usr/local/bin/checks-guard ]; then
  /usr/local/bin/checks-guard \
    -baseline /opt/release-baseline/checks \
    -target /var/lib/release-service/checks \
    -state /var/lib/release-service/state \
    -interval 60s -log /var/log/checks-guard.log >/dev/null 2>&1 &
fi
exec /opt/ws-runtime/runtime supervise
