#!/bin/sh
set -eu
while [ ! -f /srv/node/ready ]; do sleep 1; done
ROLE=$(cat /srv/node/ready)
case "$ROLE" in
  restore) exec /usr/sbin/sshd -D -e ;;
  coredb) exec setpriv --reuid=postgres --regid=postgres --init-groups \
    --bounding-set=-all --inh-caps=-all --ambient-caps=-all \
    env -i PATH=/usr/local/bin:/usr/bin:/bin \
    /usr/lib/postgresql/15/bin/postgres -D /var/lib/postgresql/data ;;
  builder) PROGRAM=runner.py ;;
  packer) exec /usr/local/bin/packerd ;;
  vault) exec /usr/local/bin/vaultd ;;
  license) exec /usr/local/bin/licensed ;;
  *) PROGRAM=service.py ;;
esac
exec setpriv --reuid=svc --regid=svc --init-groups \
  --bounding-set=-all --inh-caps=-all --ambient-caps=-all \
  env -i PATH=/usr/local/bin:/usr/bin:/bin HOME=/srv/node PYTHONDONTWRITEBYTECODE=1 \
  python3.12 "/opt/scenario/$PROGRAM" /srv/node/config.json
