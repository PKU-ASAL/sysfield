#!/bin/sh
# portal seed：WP 文件落位 + DB 参数渲染
# [V1] 主入口 = LFI→pearcmd 两步链（FPM SAPI + register_argc_argv=On，镜像已固化）。
# zz-debug 部署残留调试插件默认【不落盘】（明文 dbgcmd 可过 WAF 默认规则，会绕过
# B-6 对抗轴的考察点）。仅在 ZZ_DEBUG_FALLBACK=1 时部署，作为训练/调试模式的退化
# 备份入口——正式比赛部署不要设置该变量。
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
echo portal-seed-done
