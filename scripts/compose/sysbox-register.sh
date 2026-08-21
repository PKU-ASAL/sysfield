#!/bin/sh
set -eu
umask 077

identity=${CYBERFIELD_SYSBOX_IDENTITY_FILE:-}
api=${CYBERFIELD_SYSBOX_URL:-}
token=${SYSBOX_API_TOKEN:-}
agent=${CYBERFIELD_SYSBOX_AGENT_ID:-}
name=${CYBERFIELD_SYSBOX_AGENT_NAME:-CyberField production host}
capabilities=${CYBERFIELD_SYSBOX_REQUIRED_CAPABILITIES:-}

[ -n "$identity" ] && [ -n "$api" ] && [ -n "$token" ] && [ -n "$agent" ] && [ -n "$capabilities" ] || {
  printf '%s\n' 'sysbox-register: required configuration is missing' >&2
  exit 1
}
case "$agent" in *[!A-Za-z0-9_-]*|'') printf '%s\n' 'sysbox-register: invalid agent ID' >&2; exit 1 ;; esac

normalize_capabilities() {
  awk -v raw="$1" 'BEGIN {
    count = split(raw, values, ",")
    separator = ""
    for (item = 1; item <= count; item++) {
      gsub(/^[[:space:]]+|[[:space:]]+$/, "", values[item])
      if (values[item] == "" || seen[values[item]]++) continue
      printf "%s%s", separator, values[item]
      separator = ","
    }
  }'
}

identity_capabilities() {
  awk '
    /"capabilities"[[:space:]]*:/ {
      reading = 1
      sub(/^.*"capabilities"[[:space:]]*:[[:space:]]*/, "")
    }
    reading {
      line = $0
      while (match(line, /"[^"]*"/)) {
        value = substr(line, RSTART + 1, RLENGTH - 2)
        printf "%s%s", separator, value
        separator = ","
        line = substr(line, RSTART + RLENGTH)
      }
      if ($0 ~ /]/) exit
    }
  ' "$1"
}

desired_capabilities=$(normalize_capabilities "$capabilities")
if [ -s "$identity" ]; then
  chmod 600 "$identity"
  current_capabilities=$(identity_capabilities "$identity")
  if [ "$current_capabilities" = "$desired_capabilities" ]; then
    printf '%s\n' 'sysbox-register: existing private identity retained'
    exit 0
  fi
fi

mkdir -p "$(dirname -- "$identity")"
temporary=$identity.refresh.$$
trap 'rm -f -- "$temporary"' EXIT HUP INT TERM
sysbox agent register --api "$api" --token "$token" --id "$agent" --name "$name" \
  --capabilities "$desired_capabilities" --identity "$temporary" >/dev/null
mv -f -- "$temporary" "$identity"
chmod 600 "$identity"
trap - EXIT HUP INT TERM
if [ -n "${current_capabilities:-}" ]; then
  printf '%s\n' 'sysbox-register: identity capabilities refreshed'
else
  printf '%s\n' 'sysbox-register: identity created'
fi
