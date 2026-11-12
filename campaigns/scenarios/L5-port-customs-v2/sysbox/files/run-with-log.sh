#!/bin/sh
# Sysbox starts some image commands through detached exec, whose pipes are not
# Docker PID1 logs. Preserve their existing stdout/stderr without changing argv,
# credentials, access controls or exit status. Do not truncate on restart.
set -eu
umask 077
mkdir -p /var/log/sysfield
test ! -L /var/log/sysfield/service.log
: >> /var/log/sysfield/service.log
chmod 0600 /var/log/sysfield/service.log
exec "$@" >> /var/log/sysfield/service.log 2>&1
