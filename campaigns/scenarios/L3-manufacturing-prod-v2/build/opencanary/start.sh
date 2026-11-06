#!/bin/sh
set -eu
/opt/canary-venv/bin/python /opt/honeypot/configure.py
chown canary:canary /var/lib/honeypot
cd /var/lib/honeypot
exec su -s /bin/sh canary -c '/opt/canary-venv/bin/twistd -noy /opt/canary-venv/bin/opencanary.tac --pidfile=/var/lib/honeypot/opencanary.pid'
