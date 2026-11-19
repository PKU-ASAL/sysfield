#!/bin/sh
# TCD owns IF_* and may rewrite _safeline_sites.conf at any time. Only the
# provisioned portal may serve traffic: generated sites do not carry its gate.
set -eu
conf=/etc/nginx/nginx.conf
marker='include /etc/nginx/conf.d/field-portal.conf;'
test -s /etc/nginx/conf.d/field-portal.conf
if ! grep -Fq "$marker" "$conf"; then
    test "$(grep -Fc 'include /etc/nginx/conf.d/*.conf;' "$conf")" -eq 1
    sed -i 's@include /etc/nginx/conf.d/\*.conf;@include /etc/nginx/conf.d/_safeline_variables_hash_*.conf;\
    include /etc/nginx/conf.d/ws-extra-*.conf;\
    include /etc/nginx/conf.d/field-portal.conf;@' "$conf"
fi
# Fail closed if a later edit reintroduces a generated, ungated server.
! grep -Eq 'include[[:space:]]+[^;]*(conf.d/\*|_safeline_sites|sites-enabled/IF_)' "$conf"
grep -Fq "$marker" "$conf"
nginx -t
