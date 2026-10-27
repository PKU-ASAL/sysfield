#!/bin/sh
# portal 装配：SPA 静态文件 + 反代配置（API_IP 由 HCL 注入，每队不同）。
set -e

mkdir -p /usr/share/nginx/html/static
cp /opt/cyberfield/spa/index.html /usr/share/nginx/html/index.html
cp /opt/cyberfield/spa/app.js /usr/share/nginx/html/static/app.js
cp /opt/cyberfield/spa/app.js.map /usr/share/nginx/html/static/app.js.map
chmod 755 /usr/share/nginx/html /usr/share/nginx/html/static
find /usr/share/nginx/html -type f -exec chmod 644 {} +

sed "s/__API_IP__/${API_IP}/g" /opt/cyberfield/nginx.conf.template > /etc/nginx/conf.d/default.conf
chmod 644 /etc/nginx/conf.d/default.conf

nginx -s reload 2>/dev/null || true
