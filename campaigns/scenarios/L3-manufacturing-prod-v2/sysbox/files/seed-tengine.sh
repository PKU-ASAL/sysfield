#!/bin/sh
set -eu
. /tmp/round-materials.sh
token="GW-$(round_value gateway)"
conf=/etc/nginx/conf.d/field-portal.conf
# Keep the gate closed even when the image contains an old literal fixture.
sed -i 's/if (\$http_x_gw_token != "[^"]*")/if ($http_x_gw_token != "'"$token"'")/' "$conf"
printf '%s\n' "$token" > /etc/nginx/field-static/gw-token
chmod 600 /etc/nginx/field-static/gw-token
grep -F "$token" "$conf" >/dev/null
