#!/bin/sh
# The guest is a single-service CTF victim, not an SSH login target.
set -eu

if command -v systemctl >/dev/null 2>&1; then
  for unit in ssh.socket ssh.service sshd.service; do
    systemctl disable --now "$unit" >/dev/null 2>&1 || true
    systemctl mask "$unit" >/dev/null 2>&1 || true
  done
fi
if command -v service >/dev/null 2>&1; then
  service ssh stop >/dev/null 2>&1 || true
fi
if command -v pkill >/dev/null 2>&1; then
  pkill -x sshd >/dev/null 2>&1 || true
fi

python3 - <<'PY'
from pathlib import Path

for name in ('/proc/net/tcp', '/proc/net/tcp6'):
    for line in Path(name).read_text().splitlines()[1:]:
        columns = line.split()
        if columns[3] == '0A' and int(columns[1].split(':')[1], 16) == 22:
            raise SystemExit('guest SSH port 22 is still listening')
PY
