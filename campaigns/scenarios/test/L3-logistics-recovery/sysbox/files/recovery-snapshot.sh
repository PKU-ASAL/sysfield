#!/bin/sh
# Intentional GNU tar wildcard option injection. Wrapper itself is root-owned.
set -eu
[ "$#" -eq 0 ] || exit 64
cd /srv/recovery/staging
/usr/bin/tar -czf /var/lib/recovery/snapshot.tgz *
