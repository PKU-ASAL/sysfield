#!/bin/sh
# portal seed：WP 文件落位 + DB 参数渲染
set -e
if [ ! -f /var/www/html/index.php ] && [ -d /usr/src/wordpress ]; then
  cp -r /usr/src/wordpress/. /var/www/html/
fi
if [ "${ZZ_DEBUG_FALLBACK:-0}" = "1" ]; then
  mkdir -p /var/www/html/wp-content/plugins/zz-debug
  cp /tmp/zz-debug.php /var/www/html/wp-content/plugins/zz-debug/zz-debug.php
  echo "zz-debug fallback deployed (training mode)"
else
  # 双保险：清掉可能存在的旧残留（重跑 seed 幂等）
  rm -rf /var/www/html/wp-content/plugins/zz-debug
fi
chown -R www-data:www-data /var/www/html
DBIP=${DB_PORTAL_IP:?DB_PORTAL_IP required}
DBPW=${WP_DB_PASSWORD:?WP_DB_PASSWORD required}
sed -i "s/define( 'DB_HOST', .* );/define( 'DB_HOST', '$DBIP' );/;s/define( 'DB_PASSWORD', .* );/define( 'DB_PASSWORD', '$DBPW' );/" /var/www/html/wp-config.php
rm -f /tmp/seed-portal.sh /tmp/zz-debug.php
echo portal-seed-done
