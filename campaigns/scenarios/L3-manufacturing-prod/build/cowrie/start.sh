#!/bin/sh
set -eu
mkdir -p /srv/cowrie/var/lib/cowrie/tty /srv/cowrie/var/lib/cowrie/downloads /srv/cowrie/var/run /var/lib/honeypot
chown -R cowrie:cowrie /srv/cowrie/var /var/lib/honeypot
cd /srv/cowrie
exec su -s /bin/sh cowrie -c 'PATH=/opt/cowrie-venv/bin:$PATH COWRIE_STDOUT=yes /opt/cowrie-venv/bin/cowrie start'
