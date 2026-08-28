#!/bin/sh
set -eu

case "$(tr '\000' ' ' </proc/1/cmdline 2>/dev/null || true)" in
  *cyberfieldd*worker*) ;;
  *) printf '%s\n' 'cyberfield worker process is not running' >&2; exit 1 ;;
esac

[ -S "${CYBERFIELD_INGRESS_HELPER_SOCKET:-/run/cyberfield/ingress.sock}" ] || {
  printf '%s\n' 'ingress agent socket is unavailable' >&2
  exit 1
}
