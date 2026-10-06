#!/bin/sh
# The secret comes only from CyberField's per-assignment sensitive input.
# No stdout/stderr path prints its value.
set -eu

: "${FLAG:?missing per-assignment flag}"
case "$FLAG" in
  *[!0123456789abcdefABCDEF]*) exit 1 ;;
esac
[ "${#FLAG}" -eq 64 ] || exit 1

umask 077
printf '%s\n' "$FLAG" > /opt/cyberfield/flag
chown 65534:65534 /opt/cyberfield/flag
chmod 0400 /opt/cyberfield/flag
