#!/bin/sh
# Provisioned with the bundle: works with the existing pinned Tengine image.
# Does not reload nginx; the caller validates/activates as appropriate.
set -eu
conf=/etc/nginx/nginx.conf
include='include /etc/nginx/field-static/waf-access.conf;'
test -s /etc/nginx/field-static/waf-access.conf
if ! grep -Fq "$include" "$conf"; then
    # Fail closed on an unexpected image layout instead of silently missing logs.
    test "$(grep -Ec '^[[:space:]]*access_log[[:space:]]+off;' "$conf")" -eq 1
    sed -i 's@^[[:space:]]*access_log[[:space:]]*off;.*@    include /etc/nginx/field-static/waf-access.conf;@' "$conf"
fi
grep -Fq "$include" "$conf"
umask 027
mkdir -p /var/log/nginx
test ! -L /var/log/nginx/field-access.jsonl
# Append/create, never truncate existing evidence on restart.
: >> /var/log/nginx/field-access.jsonl
chmod 0640 /var/log/nginx/field-access.jsonl
nginx -t
