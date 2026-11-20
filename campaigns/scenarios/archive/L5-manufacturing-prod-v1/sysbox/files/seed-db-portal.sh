#!/bin/sh
# Verify the imported WordPress schema and create one idempotent readiness marker.
set -eu
: "${MYSQL_ROOT_PASSWORD:?MYSQL_ROOT_PASSWORD is required}"
export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"
mysql_root() {
  mysql --socket /var/run/mysqld/mysqld.sock -uroot "$@"
}
ready=0
for i in $(seq 1 120); do
  if mysql --protocol=TCP -h127.0.0.1 -uroot -e 'SELECT 1' >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 3
done
[ "$ready" = 1 ] || { echo 'db-portal: MySQL readiness timeout' >&2; exit 1; }
# Do not create a dummy wp_posts table: the real dump must already be imported.
mysql_root <<'SQL'
INSERT INTO wp.wp_posts
  (post_author, post_date, post_date_gmt, post_content, post_title,
   post_excerpt, post_status, comment_status, ping_status, post_name,
   to_ping, pinged, post_modified, post_modified_gmt, post_content_filtered,
   post_type)
SELECT 0, NOW(), UTC_TIMESTAMP(), '', 'Deployment readiness marker',
       '', 'private', 'closed', 'closed', 'ws-seed-marker',
       '', '', NOW(), UTC_TIMESTAMP(), '', 'post'
WHERE NOT EXISTS (
  SELECT 1 FROM wp.wp_posts WHERE post_name = 'ws-seed-marker'
);
SQL
count=$(mysql_root -N -B -e "SELECT COUNT(*) FROM wp.wp_posts WHERE post_name='ws-seed-marker'")
[ "$count" = 1 ] || { echo "db-portal: expected one marker, found $count" >&2; exit 1; }
umask 077
mkdir -p /opt/probe
config=$(mktemp /opt/probe/db.cnf.XXXXXX)
trap 'rm -f "$config"' EXIT HUP INT TERM
printf '[client]\nuser=root\npassword=%s\nhost=localhost\nsocket=/var/run/mysqld/mysqld.sock\n' "$MYSQL_ROOT_PASSWORD" > "$config"
mv "$config" /opt/probe/db.cnf
echo 'db-portal: WordPress readiness marker verified'
