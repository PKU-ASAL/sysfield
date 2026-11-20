FROM docker.1ms.run/library/php:8.2-apache
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends python3 && rm -rf /var/lib/apt/lists/*
RUN docker-php-ext-install mysqli
COPY oa/ /var/www/html/
COPY common/hardened /opt/hardened/run
COPY common/bootstrap.sh /opt/bootstrap.sh
RUN chmod 755 /opt/hardened/run /opt/bootstrap.sh \
 && chown -R www-data:www-data /var/www/html
RUN a2enmod rewrite && printf '<Directory /var/www/html>\nAllowOverride All\n</Directory>\n' > /etc/apache2/conf-enabled/ws.conf
USER root
EXPOSE 80
