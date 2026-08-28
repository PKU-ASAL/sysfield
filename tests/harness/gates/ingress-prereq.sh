#!/bin/sh
set -eu
command -v wg >/dev/null 2>&1 || { echo 'ingress prerequisite: wg is missing' >&2; exit 1; }
command -v wg-quick >/dev/null 2>&1 || { echo 'ingress prerequisite: wg-quick is missing' >&2; exit 1; }
[ -e /dev/net/tun ] || { echo 'ingress prerequisite: /dev/net/tun is missing' >&2; exit 1; }
if command -v capsh >/dev/null 2>&1; then capsh --print | grep -q 'cap_net_admin' || { echo 'ingress prerequisite: cap_net_admin is unavailable' >&2; exit 1; }; fi
echo 'ingress prerequisites: tools and tun device are present'
