#!/bin/sh
set -eu

fail() { printf 'heterogeneous prerequisites: %s\n' "$*" >&2; exit 1; }

sysbox_url=${CYBERFIELD_SYSBOX_URL:-}
sysbox_token=${CYBERFIELD_SYSBOX_TOKEN:-}
agent_id=${CYBERFIELD_SYSBOX_AGENT_ID:-}
kvm_device=${CYBERFIELD_PILOT_KVM_DEVICE:-/dev/kvm}
firecracker_binary=${CYBERFIELD_PILOT_FIRECRACKER_BINARY:-}
kernel=${CYBERFIELD_PILOT_FIRECRACKER_KERNEL:-}
rootfs=${CYBERFIELD_PILOT_FIRECRACKER_ROOTFS:-}
libvirt_image=${CYBERFIELD_PILOT_LIBVIRT_IMAGE:-}

case "$sysbox_url" in http://*|https://*) ;; *) fail 'CYBERFIELD_SYSBOX_URL must be HTTP(S)' ;; esac
[ -n "$sysbox_token" ] || fail 'CYBERFIELD_SYSBOX_TOKEN is required'
case "$agent_id" in ''|*[!A-Za-z0-9_-]*) fail 'CYBERFIELD_SYSBOX_AGENT_ID is invalid' ;; esac
for tool in curl python3 virsh qemu-img genisoimage; do
  command -v "$tool" >/dev/null 2>&1 || fail "$tool is unavailable"
done
[ -x "$firecracker_binary" ] || fail 'Firecracker binary is unavailable'
[ -r "$kvm_device" ] && [ -w "$kvm_device" ] || fail "$kvm_device is not readable and writable"
[ -n "$kernel" ] && [ -r "$kernel" ] || fail 'Firecracker kernel is unavailable'
[ -n "$rootfs" ] && [ -r "$rootfs" ] || fail 'Firecracker rootfs is unavailable'
[ -n "$libvirt_image" ] && [ -r "$libvirt_image" ] || fail 'libvirt image is unavailable'
"$firecracker_binary" --version >/dev/null 2>&1 || fail 'Firecracker cannot start'
virsh list --all >/dev/null 2>&1 || fail 'libvirt is unavailable to the Sysbox Agent user'
qemu-img info "$libvirt_image" >/dev/null 2>&1 || fail 'libvirt image is not a readable qemu image'

curl_config=$(mktemp)
agent_json=$(mktemp)
inventory_json=$(mktemp)
cleanup() { rm -f -- "$curl_config" "$agent_json" "$inventory_json"; }
trap cleanup EXIT HUP INT TERM
chmod 600 "$curl_config" "$agent_json" "$inventory_json"
printf 'header = "Authorization: Bearer %s"\nheader = "Accept: application/json"\n' "$sysbox_token" >"$curl_config"
curl -fsS --max-time 5 --config "$curl_config" "$sysbox_url/v1/agents/$agent_id" >"$agent_json" || fail 'Sysbox Agent status is unavailable'
curl -fsS --max-time 5 --config "$curl_config" "$sysbox_url/v1/agents/$agent_id/inventory" >"$inventory_json" || fail 'Sysbox Agent inventory is unavailable'

export CYBERFIELD_PILOT_AGENT_JSON=$agent_json
export CYBERFIELD_PILOT_INVENTORY_JSON=$inventory_json
export CYBERFIELD_PILOT_AGENT_ID=$agent_id
python3 - <<'PY'
import json
import os

required = {
    'docker', 'network', 'tap', 'veth', 'firecracker', 'kvm', 'libvirt',
    'guest-exec', 'guest-files',
}

def load(name):
    try:
        with open(os.environ[name], 'r', encoding='utf-8') as source:
            value = json.load(source)
    except (OSError, ValueError) as error:
        raise SystemExit('heterogeneous prerequisites: invalid Sysbox evidence: ' + str(error))
    if not isinstance(value, dict):
        raise SystemExit('heterogeneous prerequisites: invalid Sysbox evidence object')
    return value

agent_id = os.environ['CYBERFIELD_PILOT_AGENT_ID']
agent = load('CYBERFIELD_PILOT_AGENT_JSON')
inventory = load('CYBERFIELD_PILOT_INVENTORY_JSON')
if agent.get('id') != agent_id or agent.get('status') != 'online':
    raise SystemExit('heterogeneous prerequisites: Sysbox Agent is not online')
if inventory.get('agent_id') != agent_id or inventory.get('status') != 'fresh' or inventory.get('stale') is True:
    raise SystemExit('heterogeneous prerequisites: Sysbox Agent inventory is not fresh')
for label, value in [('agent', agent), ('inventory', inventory)]:
    available = {item for item in value.get('capabilities', []) if isinstance(item, str)}
    missing = sorted(required - available)
    if missing:
        raise SystemExit('heterogeneous prerequisites: Sysbox ' + label + ' is missing capabilities: ' + ','.join(missing))
PY

printf '%s\n' 'heterogeneous prerequisites: ready'
