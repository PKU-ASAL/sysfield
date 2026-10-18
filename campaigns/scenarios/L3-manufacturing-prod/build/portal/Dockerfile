FROM docker.1ms.run/library/wordpress:7.1.1-php8.3-fpm
# 凛冬之盾 portal-origin：WP 7.1.1 (php8.3-fpm) + nginx 前端（同容器双进程）
# [V1] 前提：register_argc_argv=On、short_open_tag=On、permalink 置空（seed 期）
# FPM SAPI：query string 会拆入 $_SERVER[argv]（register_argc_argv=On）——pearcmd 链可用
COPY common/hardened /opt/hardened/run
COPY common/bootstrap.sh /opt/bootstrap.sh
COPY portal/dslan-portal /var/www/html/wp-content/themes/dslan-portal
RUN chmod 755 /opt/hardened/run /opt/bootstrap.sh \
 && chown -R www-data:www-data /var/www/html/wp-content/themes/dslan-portal \
 && { echo "register_argc_argv = On"; echo "short_open_tag = On"; } > /usr/local/etc/php/conf.d/ws-v1.ini \
 # php-fpm 监听 9000（官方 fpm 镜像默认 TCP 9000）；www.conf 明确 argv 透传无碍（SAPI 行为）
 && sed -i "s/^listen = .*/listen = 9000/" /usr/local/etc/php-fpm.d/www.conf 2>/dev/null || true \
 # nginx 前端（同容器）
 && sed -i "s/archive.ubuntu.com/mirrors.aliyun.com/g; s/security.ubuntu.com/mirrors.aliyun.com/g" /etc/apt/sources.list.d/debian.sources 2>/dev/null \
 && apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends nginx \
 && rm -rf /var/lib/apt/lists/* \
 && rm -f /etc/nginx/sites-enabled/default \
 && mkdir -p /opt/flags && chown www-data:www-data /opt/flags
COPY portal/nginx-wp.conf /etc/nginx/conf.d/wp.conf
# 安装状态（站点表）由 db-portal 的 seed 注入；wp-config 静态部分烘焙
COPY portal/wp-config.php /var/www/html/wp-config.php
