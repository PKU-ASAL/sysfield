#!/bin/sh
set -eu
umask 077

state=${CYBERFIELD_SYSBOX_STATE_DIRECTORY:-}
cache=${CYBERFIELD_SYSBOX_CACHE_DIRECTORY:-}
port=${CYBERFIELD_SYSBOX_API_PORT:-9877}
case "$state" in /*) ;; *) printf '%s\n' 'render-sysbox-config: state directory must be absolute' >&2; exit 1 ;; esac
case "$cache" in /*) ;; *) printf '%s\n' 'render-sysbox-config: cache directory must be absolute' >&2; exit 1 ;; esac
case "$port" in ''|*[!0-9]*) printf '%s\n' 'render-sysbox-config: invalid API port' >&2; exit 1 ;; esac
[ "$port" -ge 1 ] && [ "$port" -le 65535 ] || { printf '%s\n' 'render-sysbox-config: invalid API port' >&2; exit 1; }
[ "$state" != / ] && [ "$cache" != / ] || { printf '%s\n' 'render-sysbox-config: unsafe directory' >&2; exit 1; }
[ ! -L "$state" ] && [ ! -L "$cache" ] || { printf '%s\n' 'render-sysbox-config: directories must not be symbolic links' >&2; exit 1; }
mkdir -p "$state" "$state/workspaces" "$state/runs" "$state/firecracker"
chmod 700 "$state" "$state/workspaces" "$state/runs" "$state/firecracker"
[ -d "$cache" ] || { printf '%s\n' 'render-sysbox-config: cache directory is unavailable' >&2; exit 1; }

tmp=$state/.sysbox.yaml.$$
trap 'rm -f -- "$tmp"' EXIT HUP INT TERM
cat >"$tmp" <<EOF
version: 1
api:
  listen: "172.17.0.1:$port"
agent:
  lease:
    offline_after: 2m
    command_ttl: 30s
  policy:
    allowed_commands: [run_assigned, session_open, node_operation, cancel_command, guest_execution, guest_file_put]
    allow_guest_exec: true
    allow_guest_files: true
paths:
  home: "$state"
  cache: "$cache"
  workspaces_dir: "$state/workspaces"
  runs_dir: "$state/runs"
state: {}
providers:
  default_policy:
    preflight: error
  docker:
    enabled: true
  network:
    enabled: true
  firecracker:
    enabled: true
    binary: "/opt/sysbox/bin/firecracker"
    workdir: "$state/firecracker"
  libvirt:
    enabled: true
artifacts:
  roots: ["$cache"]
  policy:
    cache_mode: on_demand
    verify: strict
EOF
chmod 600 "$tmp"
mv -f -- "$tmp" "$state/sysbox.yaml"
trap - EXIT HUP INT TERM
printf '%s\n' "render-sysbox-config: wrote $state/sysbox.yaml"
