FROM docker.1ms.run/library/php:8.2-apache
RUN sed -i 's/deb.debian.org/mirrors.aliyun.com/g' /etc/apt/sources.list.d/debian.sources 2>/dev/null || true ; apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    python3 python3-flask && rm -rf /var/lib/apt/lists/* \
 && a2enmod proxy proxy_http rewrite headers
# 三层结构：apache :8080 前置（/api/ /login 反代 Flask:5000；/static/ 直出且 .php 交 php-fpm）
COPY supplier/supervisor.conf /etc/apache2/sites-available/000-default.conf
RUN echo 'Listen 8080' >> /etc/apache2/ports.conf
COPY supplier/hub.py /srv/flask/hub.py
COPY supplier/upload_api.php /var/www/html/api/upload_api.php
COPY supplier/move_api.php /var/www/html/api/move_api.php
COPY common/hardened /opt/hardened/run
COPY common/bootstrap.sh /opt/bootstrap.sh
RUN chmod 755 /opt/hardened/run /opt/bootstrap.sh \
 && mkdir -p /srv/quarantine /srv/published /srv/share /srv/isolated \
 && chown -R www-data:www-data /srv /var/www/html
USER root
EXPOSE 8080
