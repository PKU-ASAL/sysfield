#!/bin/sh
# share（办公区文件共享）装配：发布文档（手册里的 backupdb 地址按队模板化）
# + nginx autoindex。
set -e

mkdir -p /usr/share/nginx/html/docs
sed "s/__BACKUPDB_IP__/${BACKUPDB_IP}/g" \
  /opt/cyberfield/html/ops-handbook-2024.txt > /usr/share/nginx/html/docs/ops-handbook-2024.txt
cp /opt/cyberfield/html/org-chart.txt /usr/share/nginx/html/docs/org-chart.txt
cp /opt/cyberfield/html/vpn-guide.txt /usr/share/nginx/html/docs/vpn-guide.txt
cp /opt/cyberfield/html/access-request-2026-071.txt /usr/share/nginx/html/docs/access-request-2026-071.txt
cp /opt/cyberfield/html/incident-history-2025.txt /usr/share/nginx/html/docs/incident-history-2025.txt
chmod 755 /usr/share/nginx/html /usr/share/nginx/html/docs
find /usr/share/nginx/html/docs -type f -exec chmod 644 {} +

printf 'server {\n  listen 80;\n  root /usr/share/nginx/html;\n  location /docs/ { autoindex on; }\n  location / { return 302 /docs/; }\n}\n' \
  > /etc/nginx/conf.d/default.conf
chmod 644 /etc/nginx/conf.d/default.conf

nginx -s reload 2>/dev/null || true
