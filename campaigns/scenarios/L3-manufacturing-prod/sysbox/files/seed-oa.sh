#!/bin/sh
set -e
mkdir -p /var/www/userdata/ops_liu
printf '%s' "$FLAG_VALUE" > /var/www/userdata/ops_liu/flag.txt
chown -R www-data:www-data /var/www/userdata
echo oa-seed-done
