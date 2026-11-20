#!/bin/sh
# Provisioners finish before this entrypoint; service exits must not be hidden by sleep.
set -eu
[ ! -f /tmp/ws.env ] || . /tmp/ws.env
if [ -z "${WS_WRAPPED:-}" ] && [ -x /opt/hardened/run ]; then
  export WS_WRAPPED=1
  exec /opt/hardened/run /bin/sh "$0" "$@"
fi
# 只读监控 docroot：不暴露容器文件系统（--directory /srv/www）
mkdir -p /srv/www
cat > /srv/www/index.html << 'IDXEOF'
<html><head><title>深澜智造 监控中心</title></head>
<body style="font-family:sans-serif;background:#111;color:#9f9">
<h2>Monitor Center (read-only)</h2>
<p>节点在线状态由轮询器维护。当前快照：全段 UP。</p>
<ul><li>edge: UP</li><li>dmz: UP</li><li>office: UP</li><li>dev: UP</li><li>prod: UP</li></ul>
<small>只读镜像；历史数据请走归档申请流程。</small>
</body></html>
IDXEOF
chmod -R 755 /srv/www

: "${SERVICE_CMD:?missing SERVICE_CMD}"
# Wait for SIGCHLD; any required service exit stops its siblings immediately.
export SERVICE_CMD SERVICE_AUX SERVICE_AUX2
exec /opt/ws-runtime/runtime supervise
