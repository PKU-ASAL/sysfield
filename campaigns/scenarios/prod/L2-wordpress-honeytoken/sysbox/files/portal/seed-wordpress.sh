#!/bin/sh
set -e

curl -fsSL --retry 5 --retry-delay 2 --retry-all-errors --max-time 90 -o /opt/sysfield/twentyfourteen.zip https://downloads.wordpress.org/theme/twentyfourteen.zip
printf '%s  %s\n' "$THEME_SHA256" /opt/sysfield/twentyfourteen.zip | sha256sum -c -

if ! php -r 'try { $db = new mysqli(getenv("WPDB_IP"), "wordpress", "wordpress", "wordpress"); $db->query("SELECT 1 FROM wp_options LIMIT 1"); } catch (Throwable $e) { exit(1); }'; then
  installed=0
  for i in $(seq 1 60); do
    if curl -fsSL -c /tmp/wp-install-cookie -b /tmp/wp-install-cookie -X POST --data-urlencode 'language=' 'http://127.0.0.1/wp-admin/install.php?step=1' -o /dev/null && \
      curl -fsSL -c /tmp/wp-install-cookie -b /tmp/wp-install-cookie -X POST 'http://127.0.0.1/wp-admin/install.php?step=2' \
        --data-urlencode 'weblog_title=Legacy Records Portal' \
        --data-urlencode 'user_name=admin' \
        --data-urlencode 'admin_password=admin123' \
        --data-urlencode 'admin_password2=admin123' \
        --data-urlencode 'pw_weak=on' \
        --data-urlencode 'admin_email=admin@example.invalid' \
        --data-urlencode 'Submit=Install WordPress' \
        --data-urlencode 'language=' -o /dev/null; then
      installed=1
      break
    fi
    sleep 5
  done
  [ "$installed" -eq 1 ] || exit 1
fi

php -r 'try { $db = new mysqli(getenv("WPDB_IP"), "wordpress", "wordpress", "wordpress"); $db->query("SELECT 1 FROM wp_options LIMIT 1"); } catch (Throwable $e) { exit(1); }'
php /opt/sysfield/seed-wordpress.php
chmod 0644 /opt/legacy/db-sync.php /opt/legacy/records-client.conf
