#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
: "${ENV_FILE:=$ROOT/.env}"
command -v docker >/dev/null || { echo 'docker is required' >&2; exit 2; }
docker compose version >/dev/null
[ "$(uname -s)" = Linux ] || { echo 'Linux is required' >&2; exit 2; }
case "$(uname -m)" in x86_64|amd64) ;; *) echo 'amd64 is required' >&2; exit 2 ;; esac
[ -e /dev/net/tun ] || { echo '/dev/net/tun is required' >&2; exit 2; }
[ -e /sys/kernel/btf/vmlinux ] || { echo '/sys/kernel/btf/vmlinux is required' >&2; exit 2; }
[ "$(cat /proc/sys/net/ipv4/ip_forward)" = 1 ] || { echo 'net.ipv4.ip_forward must be 1' >&2; exit 2; }
[ -f "$ENV_FILE" ] || { echo "ENV_FILE does not exist: $ENV_FILE" >&2; exit 2; }
(cd "$ROOT" && sha256sum -c checksums.sha256 >/dev/null)
echo 'offline bundle verification passed'
