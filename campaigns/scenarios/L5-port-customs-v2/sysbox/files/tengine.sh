#!/bin/sh
# L5 tengine (SafeLine WAF) bootstrap — adapted from the L3-manufacturing wiring.
# Real semantic engine stack: tcd (in-container) + detector/chaos (networked) + mgt.
set -eu
[ ! -f /tmp/ws.env ] || . /tmp/ws.env
if [ -z "${WS_WRAPPED:-}" ] && [ -x /opt/hardened/run ]; then
  export WS_WRAPPED=1
  exec /opt/hardened/run /bin/sh "$0" "$@"
fi

# Bound workers to the node quota (image sees host CPUs).
sed -i 's/^[[:space:]]*#*[[:space:]]*worker_processes[^;]*;/worker_processes 2;/' /etc/nginx/nginx.conf
# Route the safeline module at the networked detector/chaos (nodes on the waf net).
sed -i "s#unix:/resources/detector/snserver.sock#${DETECTOR_IP}:8000#;s#unix:/resources/chaos/stpp.sock#${CHAOS_IP}:23333#;s#unix:/app/sock/waiting_tcp.sock#${CHAOS_IP}:23334#" /etc/nginx/safeline_unix.conf
# Portal upstream + challenge server address.
sed -i "s#172.31.99.100#${PORTAL_IP}#g;s#172.31.99.10#${CHAOS_IP}#g" /etc/nginx/conf.d/field-portal.conf

# ===== L5: WAF 入口即选手接入面，无独立网关 —— 移除镜像内置网关令牌检查 =====
sed -i '/x_gw_token/d' /etc/nginx/conf.d/field-portal.conf
# 锁定 default server 归属：tcd 会渲染 sites-enabled/IF_backend_* 并随 regenerate 重写
# _safeline_sites.conf 的 include 行（文件级断链会被覆盖）。显式 default_server 标记使
# 真实流量（任意 Host）始终命中 field-portal.conf，渲染块仅捕获内部种子名，永不抢流量。
sed -i 's/listen 0.0.0.0:80;/listen 0.0.0.0:80 default_server;/' /etc/nginx/conf.d/field-portal.conf
# mgt 站点(id=2)会让 tcd 渲染 sites-enabled/IF_backend_*；其 server 块的 if-host-rewrite
# 若被 _safeline_sites.conf include 会抢走 :80 default server，与 field-portal.conf 冲突。
# 断开 include：tcd 渲染照常发生（mgt 认为站点已发布，事件归属依赖该记录），渲染块永不加载。
sed -i 's#include /etc/nginx/sites-enabled/IF_\*;##' /etc/nginx/conf.d/_safeline_sites.conf

# ===== L5 补充规则（nginx 层：sqlmap/nuclei/工具 UA、注入形状） =====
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
}
WSRULES

sed -i '/listen 0.0.0.0:80;/a\
    if ($ws_tool_ua) { return 403; }\
    if ($query_string ~* "(\\$\\(|%24%28)") { return 403; }\
    if ($query_string ~* "(%60|%7Cid|%3Bid)") { return 403; }\
    if ($query_string ~* "(php://filter|php%3A%2F%2Ffilter)") { return 403; }\
    if ($query_string ~* "(O%3A%5Cd|a%3A%5Cd%3A%7B)") { return 403; }\
' /etc/nginx/conf.d/field-portal.conf

# ===== L5 v2 豁免通道：30MB+ 大附件流式上传（业务豁免——考察覆盖面而非绕过术） =====
cat > /etc/nginx/field-static/l5-v2-exempt.conf << 'V2CONF'
    # v2 EXEMPT CHANNEL: streaming upload, NO semantic inspection
    # Business reason: 30MB+ customs scan files, WAF timeout caused business impact
    # (2026-03 公告：大附件上传通道切换至 v2)
    location ^~ /api/v2/attachment/ {
        t1k_intercept off;
        tx_intercept off;
        proxy_request_buffering off;
        client_max_body_size 0;
        # Set-Cookie 泄露响应需要大头部缓冲（与 busy_buffers 约束对齐）
        proxy_buffer_size 256k;
        proxy_buffers 4 256k;
        proxy_busy_buffers_size 512k;
        proxy_pass http://field_portal_backend;
        include proxy_params;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        include /etc/nginx/field-static/proxy.conf;
    }
V2CONF
sed -i '/listen 0.0.0.0:80;/r /etc/nginx/field-static/l5-v2-exempt.conf' /etc/nginx/conf.d/field-portal.conf

# ===== L5 v2 direct port (L4 relay: 30MB+ attachments skip semantic inspection) =====
# nginx.conf stream{} includes /etc/nginx/stream-conf.d/* (t1k image native support)
mkdir -p /etc/nginx/stream-conf.d
# Connection-level evidence only: keep the intended L4 bypass and upstream.
# This format is written at stream{} scope, not HTTP scope. Never log payloads.
cat > /etc/nginx/stream-conf.d/l5-stream-log-format.conf <<'STREAMLOG'
log_format l5_stream escape=json '{"time":"$time_iso8601","remote_addr":"$remote_addr","remote_port":"$remote_port","server_addr":"$server_addr","server_port":"$server_port","protocol":"$protocol","status":"$status","bytes_sent":"$bytes_sent","bytes_received":"$bytes_received","session_time":"$session_time","upstream_addr":"$upstream_addr"}';
STREAMLOG
mkdir -p /var/log/nginx
test ! -L /var/log/nginx/field-stream.jsonl
touch /var/log/nginx/field-stream.jsonl
chmod 0640 /var/log/nginx/field-stream.jsonl
cat > /etc/nginx/stream-conf.d/l5-v2-stream.conf <<STREAMCONF
server {
    listen 8080;
    access_log /var/log/nginx/field-stream.jsonl l5_stream;
    proxy_pass ${PORTAL_IP}:80;
}
STREAMCONF

if ! nginx -t 2>/dev/null; then
    echo "WARN: custom rules failed nginx -t, removing extras" >&2
    sed -i '/ws_tool_ua/d;/query_string ~* "(..\$/d;/location \^~ \/api\/v2\/attachment\//,/^    }$/d' /etc/nginx/conf.d/field-portal.conf
    rm -f /etc/nginx/conf.d/ws-extra-rules.conf
    nginx -t 2>&1 | head -3
fi

# JSON access logging（含 403 早退——观测面）
sh /tmp/enable-waf-access.sh

mkdir -p /app/sock /resources/chaos /resources/detector
mkdir -p /opt/probe
base64 -d /tmp/probe-service.b64 > /opt/probe/socket-bridge
chmod +x /opt/probe/socket-bridge
: "${SERVICE_CMD:?missing SERVICE_CMD}"
export SERVICE_CMD SERVICE_AUX SERVICE_AUX2
exec /opt/ws-runtime/runtime supervise
