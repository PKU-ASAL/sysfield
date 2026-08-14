#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/../.." && pwd -P)
runtime_root=${CYBERFIELD_SINGLE_HOST_RUNTIME:-$repo_root/data/runtime}

case "$runtime_root" in /*) ;; *) printf 'single-host: runtime root must be absolute\n' >&2; exit 1 ;; esac
if [ "$runtime_root" = / ] || [ -L "$runtime_root" ] || [ -L "$(dirname -- "$runtime_root")" ]; then
	printf 'single-host: refusing unsafe or symbolic-link runtime root: %s\n' "$runtime_root" >&2
	exit 1
fi

[ -f "$runtime_root/cyberfield.env" ] || {
	printf 'single-host: not started (%s is absent)\n' "$runtime_root/cyberfield.env"
	exit 1
}
. "$runtime_root/cyberfield.env"

status_pid() {
	service=$1
	file=$runtime_root/$service.pid
	if [ ! -f "$file" ]; then
		printf '%-14s %s\n' "$service" absent
		return 1
	fi
	if [ -L "$file" ]; then
		printf '%-14s unsafe symbolic-link ownership record\n' "$service"
		return 1
	fi
	IFS="	" read -r pid marker <"$file"
	if [ -r "/proc/$pid/cmdline" ] && tr '\000' ' ' <"/proc/$pid/cmdline" | grep -F -- "$marker" >/dev/null; then
		printf '%-14s running (PID %s)\n' "$service" "$pid"
		return 0
	fi
	printf '%-14s stale or identity mismatch (PID %s)\n' "$service" "$pid"
	return 1
}

failed=0
status_pid sysbox-api || failed=1
status_pid sysbox-agent || failed=1
status_pid cyberfieldd || failed=1

if CYBERFIELD_SINGLE_HOST_HTTP_TOKEN=$SYSBOX_API_TOKEN sh "$script_dir/check.sh" agent "$CYBERFIELD_SYSBOX_URL" "$CYBERFIELD_SYSBOX_AGENT_ID" >/dev/null 2>&1; then
	printf '%-14s ready (%s)\n' sysbox "$CYBERFIELD_SYSBOX_URL"
else
	printf '%-14s not ready (%s)\n' sysbox "$CYBERFIELD_SYSBOX_URL"
	failed=1
fi
if curl -fsS --max-time 3 "$CYBERFIELD_API_URL/v1/health" >/dev/null 2>&1; then
	printf '%-14s ready (%s)\n' cyberfield "$CYBERFIELD_API_URL"
else
	printf '%-14s not ready (%s)\n' cyberfield "$CYBERFIELD_API_URL"
	failed=1
fi
exit "$failed"
