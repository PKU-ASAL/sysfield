#!/bin/sh
# PID 1 stays alive as a root supervisor: the business process runs as svc, so
# a foothold inside a service can kill its own process but not the supervisor.
# Every exit is logged and the service is restarted, keeping the node (and the
# portal entry) reachable without an operator reset.
set -eu
while [ ! -f /srv/node/ready ]; do sleep 1; done
ROLE=$(cat /srv/node/ready)
LOG=/srv/node/logs/supervisor.jsonl
log_supervisor() {
  mkdir -p /srv/node/logs 2>/dev/null || true
  chown svc:svc /srv/node/logs 2>/dev/null || true
  touch "$LOG" 2>/dev/null && chown svc:svc "$LOG" 2>/dev/null || true
  printf '{"ts":"%s","role":"%s","event":"%s","exit":"%s"}\n' \
    "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$ROLE" "$1" "${2:-}" >> "$LOG" 2>/dev/null || true
  echo "supervisor: $ROLE $1 ${2:-}" >&2
}
case "$ROLE" in
  restore) exec /usr/sbin/sshd -D -e ;;
  coredb) exec setpriv --reuid=postgres --regid=postgres --init-groups \
    --bounding-set=-all --inh-caps=-all --ambient-caps=-all \
    env -i PATH=/usr/local/bin:/usr/bin:/bin \
    /usr/lib/postgresql/15/bin/postgres -D /var/lib/postgresql/data ;;
  packer) BINARY=/usr/local/bin/packerd ;;
  vault) BINARY=/usr/local/bin/vaultd ;;
  license) BINARY=/usr/local/bin/licensed ;;
  builder) PROGRAM=runner.py ;;
  *) PROGRAM=service.py ;;
esac

if [ -n "${BINARY:-}" ]; then
  log_supervisor started
  while :; do
    status=0
    "$BINARY" || status=$?
    log_supervisor exited "$status"
    sleep 1
  done
fi

log_supervisor started
while :; do
  status=0
  setpriv --reuid=svc --regid=svc --init-groups \
    --bounding-set=-all --inh-caps=-all --ambient-caps=-all \
    env -i PATH=/usr/local/bin:/usr/bin:/bin HOME=/srv/node PYTHONDONTWRITEBYTECODE=1 \
    python3.12 "/opt/scenario/$PROGRAM" /srv/node/config.json || status=$?
  log_supervisor exited "$status"
  sleep 1
done