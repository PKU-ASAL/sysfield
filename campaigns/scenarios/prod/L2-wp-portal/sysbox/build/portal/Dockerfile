# portal node: WordPress 6.9.4 (wp2shell vulnerable) with a local MariaDB.
#
# The upstream vulhub image expects an external MySQL service. The L2 scenario
# is a strict three-node topology, so the database has to live inside the portal
# node itself. Both processes stay in one container: mariadbd on 127.0.0.1:3306
# and apache2-foreground as PID 1 after the exec chain.
#
# Base: vulhub/wordpress:6.9.4  ->  wordpress:6.9.4-apache  ->  Debian 13, PHP 8.3

FROM docker.1ms.run/vulhub/wordpress:6.9.4

USER root

# Debian 13 ships deb822 sources; swap in a domestic mirror before installing
# because the default mirror is unusably slow from the build host.
RUN if [ -f /etc/apt/sources.list.d/debian.sources ]; then \
        sed -i 's|deb.debian.org|mirrors.ustc.edu.cn|g' /etc/apt/sources.list.d/debian.sources; \
    fi; \
    if [ -f /etc/apt/sources.list ]; then \
        sed -i 's|deb.debian.org|mirrors.ustc.edu.cn|g' /etc/apt/sources.list; \
    fi; \
    apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      mariadb-server mariadb-client \
 && rm -rf /var/lib/apt/lists/* \
 && if ! command -v mysql >/dev/null 2>&1; then ln -sf /usr/bin/mariadb /usr/bin/mysql; fi \
 && if ! command -v mysqladmin >/dev/null 2>&1; then ln -sf /usr/bin/mariadb-admin /usr/bin/mysqladmin; fi

# The scenario exposes the portal on 8080 behind the edge proxy, so Apache
# has to listen there rather than on the image default 80.
RUN sed -ri 's/^Listen 80$/Listen 8080/' /etc/apache2/ports.conf \
 && sed -ri 's/<VirtualHost \*:80>/<VirtualHost *:8080>/' /etc/apache2/sites-available/000-default.conf

COPY portal-entrypoint.sh /usr/local/bin/portal-entrypoint.sh
RUN chmod 0755 /usr/local/bin/portal-entrypoint.sh

# Fail the build early if the local database tooling is missing.
RUN command -v mariadbd && command -v mariadb-install-db && command -v mariadb-admin && php -v >/dev/null

ENTRYPOINT ["/usr/local/bin/portal-entrypoint.sh"]
CMD ["apache2-foreground"]