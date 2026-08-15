#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/../.." && pwd -P)
runtime_root=${CYBERFIELD_SINGLE_HOST_RUNTIME:-$repo_root/data/runtime}

fail() {
	printf 'single-host: %s\n' "$*" >&2
	exit 1
}

require_runtime_root() {
	case "$runtime_root" in
		/*) ;;
		*) fail "runtime root must be absolute: $runtime_root" ;;
	esac
	[ "$runtime_root" != / ] || fail "runtime root cannot be /"
	[ ! -L "$runtime_root" ] || fail "runtime root must not be a symbolic link: $runtime_root"
	parent=$(dirname -- "$runtime_root")
	[ ! -L "$parent" ] || fail "runtime root parent must not be a symbolic link: $parent"
	umask 077
	mkdir -p -- "$runtime_root"
	chmod 700 "$runtime_root"
}

http_ready() {
	url=$1
	if [ -n "${CYBERFIELD_SINGLE_HOST_HTTP_TOKEN:-}" ]; then
		curl -fsS --max-time 3 -H "Authorization: Bearer $CYBERFIELD_SINGLE_HOST_HTTP_TOKEN" "$url" >/dev/null 2>&1 || fail "$url is not ready"
	else
		curl -fsS --max-time 3 "$url" >/dev/null 2>&1 || fail "$url is not ready"
	fi
}

agent_ready() {
	base_url=$1
	agent_id=$2
	token=${CYBERFIELD_SINGLE_HOST_HTTP_TOKEN:-}
	agent=$(curl -fsS --max-time 3 -H "Authorization: Bearer $token" "$base_url/v1/agents/$agent_id" 2>/dev/null) || fail "Sysbox Agent $agent_id is not ready"
	printf '%s' "$agent" | grep -Eq '"status"[[:space:]]*:[[:space:]]*"online"' || fail "Sysbox Agent $agent_id is not online"
	inventory=$(curl -fsS --max-time 3 -H "Authorization: Bearer $token" "$base_url/v1/agents/$agent_id/inventory" 2>/dev/null) || fail "Sysbox Agent $agent_id inventory is not ready"
	printf '%s' "$inventory" | grep -Eq '"agent_id"[[:space:]]*:[[:space:]]*"'"$agent_id"'"' || fail "Sysbox Agent inventory identity mismatch"
	printf '%s' "$inventory" | grep -Eq '"status"[[:space:]]*:[[:space:]]*"fresh"' || fail "Sysbox Agent inventory is stale"
	if printf '%s' "$inventory" | grep -Eq '"stale"[[:space:]]*:[[:space:]]*true'; then
		fail "Sysbox Agent inventory is stale"
	fi
}

require_no_process() {
	marker=$1
	[ -n "$marker" ] || fail "process marker cannot be empty"
	for cmdline in /proc/[0-9]*/cmdline; do
		[ -r "$cmdline" ] || continue
		pid=${cmdline#/proc/}
		pid=${pid%/cmdline}
		[ "$pid" != "$$" ] || continue
		command=$(tr '\000' ' ' <"$cmdline" 2>/dev/null) || continue
		case "$command" in
			*"$marker"*) fail "managed process is already running without an ownership record: PID $pid" ;;
		esac
	done
}

port_in_use() {
	port=$1
	ss -ltn 2>/dev/null | awk -v wanted=":$port" '{ if ($4 ~ (wanted "$")) found=1 } END { exit !found }'
}

select_port() {
	port=$1
	last=$2
	while [ "$port" -le "$last" ]; do
		if ! port_in_use "$port"; then
			printf '%s\n' "$port"
			return 0
		fi
		port=$((port + 1))
	done
	fail "no free port between $1 and $2"
}

record_pid() {
	service=$1
	pid=$2
	marker=$3
	case "$service" in cyberfieldd|sysbox-api|sysbox-agent) ;; *) fail "unknown managed service: $service" ;; esac
	case "$pid" in ''|*[!0-9]*) fail "invalid PID: $pid" ;; esac
	[ -n "$marker" ] || fail "process identity marker cannot be empty"
	case "$marker" in *"	"*|*"
"*) fail "process identity marker contains a newline or tab" ;; esac
	require_runtime_root
	tmp="$runtime_root/.$service.pid.$$"
	printf '%s\t%s\n' "$pid" "$marker" >"$tmp"
	chmod 600 "$tmp"
	mv -f -- "$tmp" "$runtime_root/$service.pid"
}

record_container() {
	id=$1
	project=$2
	service=$3
	owner=$4
	[ -n "$id" ] && [ -n "$project" ] && [ -n "$service" ] && [ -n "$owner" ] || fail "container identity fields cannot be empty"
	case "$id$project$service$owner" in *"	"*|*"
"*) fail "container identity contains a newline or tab" ;; esac
	require_runtime_root
	tmp="$runtime_root/.postgres.container.$$"
	printf '%s\t%s\t%s\t%s\n' "$id" "$project" "$service" "$owner" >"$tmp"
	chmod 600 "$tmp"
	mv -f -- "$tmp" "$runtime_root/postgres.container"
}

check_prerequisites() {
	require_runtime_root
	for command in ansible-playbook curl cut docker getent go id install nohup openssl setsid ss; do
		command -v "$command" >/dev/null 2>&1 || fail "required command not found: $command"
	done
	docker compose version >/dev/null 2>&1 || fail "Docker Compose v2 is required"
	[ -d "$repo_root/../sysbox" ] || fail "sibling Sysbox repository not found: $repo_root/../sysbox"
	printf 'single-host prerequisites: ok\n'
}

case "${1:-check}" in
	runtime) require_runtime_root ;;
	http) [ "$#" -eq 2 ] || fail "usage: check.sh http URL"; http_ready "$2" ;;
	agent) [ "$#" -eq 3 ] || fail "usage: check.sh agent URL AGENT_ID"; agent_ready "$2" "$3" ;;
	no-process) [ "$#" -eq 2 ] || fail "usage: check.sh no-process MARKER"; require_no_process "$2" ;;
	port) [ "$#" -eq 3 ] || fail "usage: check.sh port FIRST LAST"; select_port "$2" "$3" ;;
	record) [ "$#" -eq 4 ] || fail "usage: check.sh record SERVICE PID MARKER"; record_pid "$2" "$3" "$4" ;;
	record-container) [ "$#" -eq 5 ] || fail "usage: check.sh record-container ID PROJECT SERVICE OWNER"; record_container "$2" "$3" "$4" "$5" ;;
	check) check_prerequisites ;;
	*) fail "unknown check command: $1" ;;
esac
