#!/bin/sh
set -eu
umask 077

api=${CYBERFIELD_API_URL:-http://127.0.0.1:9880}
admin_token=${CYBERFIELD_ADMIN_TOKEN:-}
sandbox=${CYBERFIELD_INGRESS_SANDBOX:-}
peer_sandbox=${CYBERFIELD_INGRESS_PEER_SANDBOX:-}
gateway_host=${CYBERFIELD_INGRESS_GATEWAY_HOST:-10.250.0.1}
host_probe_port=${CYBERFIELD_INGRESS_HOST_PROBE_PORT:-19980}
timeout=${CYBERFIELD_INGRESS_TIMEOUT:-60}
poll=${CYBERFIELD_INGRESS_POLL_INTERVAL:-1}
transport_host=${CYBERFIELD_INGRESS_TRANSPORT_HOST:-192.0.2.1/30}
transport_runner=${CYBERFIELD_INGRESS_TRANSPORT_RUNNER:-192.0.2.2/30}
transport_endpoint=${transport_host%/*}
ns="cyberfield-runner-$$"
suffix=$(printf '%s' "$$" | tail -c 7)
host_veth="cfh$suffix"
runner_veth="cfr$suffix"
profile_file="${TMPDIR:-/tmp}/cfwg-$$.conf"
peer_profile_file="${TMPDIR:-/tmp}/cfwg-peer-$$.conf"
host_probe_log="${TMPDIR:-/tmp}/cfwg-host-probe-$$.log"
host_probe_root="${TMPDIR:-/tmp}/cfwg-host-probe-$$"
lease=""
peer_lease=""
host_probe_pid=""

fail() { echo "single-host ingress: $*" >&2; exit 1; }
api_curl() {
	if [ -n "$admin_token" ]; then
		command curl -H "Authorization: Bearer $admin_token" "$@"
	else
		command curl "$@"
	fi
}
cleanup() {
	if [ -n "$host_probe_pid" ]; then
		kill "$host_probe_pid" >/dev/null 2>&1 || true
		wait "$host_probe_pid" >/dev/null 2>&1 || true
	fi
	if [ -n "$ns" ] && ip netns list 2>/dev/null | awk '{print $1}' | grep -Fxq "$ns"; then
		ip netns exec "$ns" wg-quick down "$profile_file" >/dev/null 2>&1 || true
		ip netns delete "$ns" >/dev/null 2>&1 || true
	fi
	ip link delete "$host_veth" >/dev/null 2>&1 || true
	[ -z "$peer_lease" ] || api_curl -fsS -X POST "$api/v1/access-leases/$peer_lease/revoke" >/dev/null 2>&1 || true
	[ -z "$lease" ] || api_curl -fsS -X POST "$api/v1/access-leases/$lease/revoke" >/dev/null 2>&1 || true
	rm -f "$profile_file" "$peer_profile_file" "$host_probe_log"
	rmdir "$host_probe_root" >/dev/null 2>&1 || true
}
trap cleanup EXIT HUP INT TERM

[ "$(id -u)" -eq 0 ] || fail "run as root for real network namespace validation"
[ -n "$sandbox" ] || fail "set CYBERFIELD_INGRESS_SANDBOX"
[ -n "$peer_sandbox" ] || fail "set CYBERFIELD_INGRESS_PEER_SANDBOX"
[ "$sandbox" != "$peer_sandbox" ] || fail "target and peer Sandbox must differ"
[ "$transport_host" != "$transport_runner" ] || fail "transport host and Runner addresses must differ"
for command in curl jq ip python3 wg wg-quick; do command -v "$command" >/dev/null 2>&1 || fail "$command command is required"; done

wait_state() {
	id=$1; wanted=$2; elapsed=0
	while [ "$elapsed" -lt "$timeout" ]; do
		raw=$(api_curl -fsS "$api/v1/access-leases/$id") || true
	state=$(printf '%s' "$raw" | jq -r '.state // empty' 2>/dev/null || true)
	[ "$state" = "$wanted" ] && return 0
	[ "$state" = failed ] && fail "lease $id entered failed state"
	sleep "$poll"; elapsed=$((elapsed + poll))
	done
	fail "lease $id did not reach $wanted within ${timeout}s (last state: ${state:-unknown})"
}

download_profile_once() {
	id=$1 token=$2 destination=$3
	api_curl -fsS -X POST -H "X-CyberField-Profile-Token: $token" "$api/v1/access-leases/$id/profile" >"$destination"
	chmod 600 "$destination"
	code=$(api_curl -s -o /dev/null -w '%{http_code}' -X POST -H "X-CyberField-Profile-Token: $token" "$api/v1/access-leases/$id/profile")
	[ "$code" = 410 ] || fail "profile was not single-use immediately after download (second download HTTP $code)"
}

api_curl -fsS "$api/v1/sandboxes/$sandbox" | jq -e '.state == "ready"' >/dev/null || fail "target Sandbox is not ready"
api_curl -fsS "$api/v1/sandboxes/$peer_sandbox" | jq -e '.state == "ready"' >/dev/null || fail "peer Sandbox is not ready"

response=$(api_curl -fsS -X POST "$api/v1/sandboxes/$sandbox/access-leases")
lease=$(printf '%s' "$response" | jq -er .id)
token=$(printf '%s' "$response" | jq -er .profile_token)
wait_state "$lease" active
download_profile_once "$lease" "$token" "$profile_file"
grep -q '^\[Interface\]$' "$profile_file" || fail "invalid WireGuard profile"
grep -q '^AllowedIPs = ' "$profile_file" || fail "profile has no AllowedIPs"
target_cidr=$(awk -F'= ' '/^AllowedIPs = /{print $2; exit}' "$profile_file")

peer_response=$(api_curl -fsS -X POST "$api/v1/sandboxes/$peer_sandbox/access-leases")
peer_lease=$(printf '%s' "$peer_response" | jq -er .id)
peer_token=$(printf '%s' "$peer_response" | jq -er .profile_token)
wait_state "$peer_lease" active
download_profile_once "$peer_lease" "$peer_token" "$peer_profile_file"
peer_cidr=$(awk -F'= ' '/^AllowedIPs = /{print $2; exit}' "$peer_profile_file")
[ -n "$peer_cidr" ] || fail "peer Sandbox profile has no managed CIDR"
[ "$peer_cidr" != "$target_cidr" ] || fail "target and peer Sandboxes resolved to the same CIDR"
api_curl -fsS -X POST "$api/v1/access-leases/$peer_lease/revoke" >/dev/null
wait_state "$peer_lease" revoked
peer_lease=""

# A Runner can modify its local routes. Include the peer CIDR deliberately so
# the isolation assertion exercises the gateway policy, not missing client routing.
sed -i "s|^AllowedIPs = .*|&, $peer_cidr, $gateway_host/32|" "$profile_file"
sed -i "s|^Endpoint = .*|Endpoint = $transport_endpoint:51820|" "$profile_file"

ip netns add "$ns"
ip netns exec "$ns" ip link set lo up
ip link add "$host_veth" type veth peer name "$runner_veth"
ip link set "$runner_veth" netns "$ns"
ip address add "$transport_host" dev "$host_veth"
ip link set "$host_veth" up
ip netns exec "$ns" ip address add "$transport_runner" dev "$runner_veth"
ip netns exec "$ns" ip link set "$runner_veth" up
ip netns exec "$ns" wg-quick up "$profile_file"

target_host=$(printf '%s' "$target_cidr" | awk -F/ '{split($1,a,"."); printf "%d.%d.%d.10",a[1],a[2],a[3]}')
ip netns exec "$ns" curl --connect-timeout 5 --max-time 10 -fsS "http://$target_host/" >/dev/null || fail "target Sandbox service is unreachable"

mkdir -m 700 "$host_probe_root"
python3 -m http.server "$host_probe_port" --bind "$gateway_host" --directory "$host_probe_root" >"$host_probe_log" 2>&1 &
host_probe_pid=$!
probe_elapsed=0
until curl --connect-timeout 1 --max-time 2 -fsS "http://$gateway_host:$host_probe_port/" >/dev/null 2>&1; do
	kill -0 "$host_probe_pid" >/dev/null 2>&1 || fail "host-local probe failed to start"
	[ "$probe_elapsed" -lt 5 ] || fail "host-local probe did not become ready"
	sleep 1
	probe_elapsed=$((probe_elapsed + 1))
done
if ip netns exec "$ns" curl --connect-timeout 3 --max-time 5 -fsS "http://$gateway_host:$host_probe_port/" >/dev/null 2>&1; then
	fail "host-local service unexpectedly reachable through WireGuard"
fi
peer_host=$(printf '%s' "$peer_cidr" | awk -F/ '{split($1,a,"."); printf "%d.%d.%d.10",a[1],a[2],a[3]}')
if ip netns exec "$ns" curl --connect-timeout 3 --max-time 5 -fsS "http://$peer_host/" >/dev/null 2>&1; then
	fail "cross-Sandbox service unexpectedly reachable at $peer_host"
fi

api_curl -fsS -X POST "$api/v1/access-leases/$lease/revoke" >/dev/null
wait_state "$lease" revoked
completed_lease=$lease
lease=""
echo "single-host ingress: real Runner namespace reached target, cross-Sandbox and host-local access were denied, lease $completed_lease revoked"
