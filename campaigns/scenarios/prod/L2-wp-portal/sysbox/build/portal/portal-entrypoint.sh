#!/bin/sh
# portal entrypoint: local MariaDB first, then the upstream WordPress entrypoint.
#
# The upstream wrapper starts a background auto-install job that waits for
# /var/www/html/wp-config.php and for the database, then installs WordPress with
# admin/admin and the default "Hello world!" post that wp2shell relies on.
set -eu

DATADIR=/var/lib/mysql
RUNDIR=/run/mysqld
SOCK="$RUNDIR/mysqld.sock"

DB_NAME="${WORDPRESS_DB_NAME:-wordpress}"
DB_USER="${WORDPRESS_DB_USER:-wordpress}"
DB_PASS="${WORDPRESS_DB_PASSWORD:-wordpress}"

mkdir -p "$RUNDIR" "$DATADIR" /var/log/mysql
chown -R mysql:mysql "$RUNDIR" "$DATADIR" /var/log/mysql

if [ ! -d "$DATADIR/mysql" ]; then
    echo "portal: initialising local mariadb datadir" >&2
    mariadb-install-db --user=mysql --datadir="$DATADIR" --skip-test-db >/dev/null 2>&1 || {
        echo "portal: mariadb-install-db failed" >&2
        exit 1
    }
fi

echo "portal: starting local mariadb on 127.0.0.1:3306" >&2
mariadbd --user=mysql \
    --datadir="$DATADIR" \
    --bind-address=127.0.0.1 \
    --port=3306 \
    --socket="$SOCK" \
    --skip-name-resolve \
    --skip-log-bin \
    --innodb-buffer-pool-size=128M \
    --max-connections=64 &
MYSQLD_PID=$!

i=0
while [ "$i" -lt 120 ]; do
    if mariadb-admin --socket="$SOCK" ping --silent >/dev/null 2>&1; then
        break
    fi
    if ! kill -0 "$MYSQLD_PID" 2>/dev/null; then
        echo "portal: mariadbd exited during startup" >&2
        exit 1
    fi
    sleep 1
    i=$((i + 1))
done

if ! mariadb --socket="$SOCK" -uroot -e 'SELECT 1' >/dev/null 2>&1; then
    echo "portal: mariadb did not become ready" >&2
    exit 1
fi

mariadb --socket="$SOCK" -uroot <<SQL
CREATE DATABASE IF NOT EXISTS \`${DB_NAME}\` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE USER IF NOT EXISTS '${DB_USER}'@'127.0.0.1' IDENTIFIED BY '${DB_PASS}';
CREATE USER IF NOT EXISTS '${DB_USER}'@'localhost' IDENTIFIED BY '${DB_PASS}';
GRANT ALL PRIVILEGES ON \`${DB_NAME}\`.* TO '${DB_USER}'@'127.0.0.1';
GRANT ALL PRIVILEGES ON \`${DB_NAME}\`.* TO '${DB_USER}'@'localhost';
FLUSH PRIVILEGES;
SQL

echo "portal: handing over to the WordPress entrypoint" >&2
exec docker-entrypoint-wrapper.sh "$@"