#!/bin/sh
set -eu
umask 077

port=${CYBERFIELD_SYSBOX_API_PORT:-9877}
case "$port" in ''|*[!0-9]*) printf '%s\n' 'render-sysbox-config: invalid API port' >&2; exit 1 ;; esac
[ "$port" -ge 1 ] && [ "$port" -le 65535 ] || { printf '%s\n' 'render-sysbox-config: invalid API port' >&2; exit 1; }

# sysbox 的标准默认 home/cache。cyberfield 不再自定义这些路径——引擎零件归 sysbox。
home=/var/lib/sysbox
cache=/var/cache/sysbox
state=$home/state

mkdir -p "$state" "$home/workspaces" "$home/runs" "$home/firecracker" "$home/libvirt" \
  "$cache/tools" "$cache/kernel" "$cache/artifacts"
# state 存 sysbox.yaml + agent identity（含密钥），保持 owner-only。工位与 cache 里
# 的磁盘镜像/内核要由宿主机 libvirt-qemu 或 agent 进程进入，保持 world-executable。
chmod 700 "$state"
chmod 755 "$home/firecracker" "$home/libvirt" "$cache" "$cache/tools" "$cache/kernel" "$cache/artifacts"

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
  home: "$home"
  cache: "$cache"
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
    binary: "$cache/tools/firecracker"
    kernel: "$cache/kernel/vmlinux-5.10.245"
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
