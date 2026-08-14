#!/bin/sh
set -u

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/../.." && pwd -P)
runtime_root=${CYBERFIELD_SINGLE_HOST_RUNTIME:-$repo_root/data/runtime}
compose_file=$repo_root/deployments/compose/compose.yaml
compose_project=${CYBERFIELD_SINGLE_HOST_COMPOSE_PROJECT:-cyberfield-single-host}
stop_timeout=${CYBERFIELD_SINGLE_HOST_STOP_TIMEOUT:-5}
failed=0

case "$stop_timeout" in ''|*[!0-9]*) printf 'single-host: invalid stop timeout\n' >&2; exit 1 ;; esac

case "$runtime_root" in /*) ;; *) printf 'single-host: runtime root must be absolute\n' >&2; exit 1 ;; esac
if [ "$runtime_root" = / ] || [ -L "$runtime_root" ] || [ -L "$(dirname -- "$runtime_root")" ]; then
	printf 'single-host: refusing unsafe or symbolic-link runtime root: %s\n' "$runtime_root" >&2
	exit 1
fi

stop_pid() {
	service=$1
	file=$runtime_root/$service.pid
	[ -f "$file" ] || return 0
	if [ -L "$file" ]; then
		printf 'single-host: refusing symbolic-link ownership file: %s\n' "$file" >&2
		failed=1
		return
	fi
	IFS="	" read -r pid marker <"$file" || {
		printf 'single-host: invalid ownership file: %s\n' "$file" >&2
		failed=1
		return
	}
	case "$pid" in ''|*[!0-9]*) printf 'single-host: invalid PID in %s\n' "$file" >&2; failed=1; return ;; esac
	if [ ! -r "/proc/$pid/cmdline" ]; then
		printf 'single-host: %s is not running; removing stale ownership record\n' "$service"
		rm -f -- "$file"
		return
	fi
	cmdline=$(tr '\000' ' ' <"/proc/$pid/cmdline")
	case "$cmdline" in
		*"$marker"*) ;;
		*) printf 'single-host: refusing to stop %s: PID %s identity mismatch\n' "$service" "$pid" >&2; failed=1; return ;;
	esac
	if kill -TERM "$pid" 2>/dev/null; then
		remaining=$stop_timeout
		while [ -r "/proc/$pid/cmdline" ] && [ "$remaining" -gt 0 ]; do
			sleep 1
			remaining=$((remaining - 1))
		done
		if [ -r "/proc/$pid/cmdline" ]; then
			cmdline=$(tr '\000' ' ' <"/proc/$pid/cmdline")
			case "$cmdline" in
				*"$marker"*) ;;
				*) printf 'single-host: refusing to force-stop %s: PID %s identity changed\n' "$service" "$pid" >&2; failed=1; return ;;
			esac
			if ! kill -KILL "$pid" 2>/dev/null; then
				printf 'single-host: failed to force-stop owned %s (PID %s)\n' "$service" "$pid" >&2
				failed=1
				return
			fi
			remaining=5
			while [ -r "/proc/$pid/cmdline" ] && [ "$remaining" -gt 0 ]; do
				sleep 1
				remaining=$((remaining - 1))
			done
			if [ -r "/proc/$pid/cmdline" ]; then
				printf 'single-host: owned %s PID %s did not exit after SIGKILL\n' "$service" "$pid" >&2
				failed=1
				return
			fi
			printf 'single-host: force-stopped owned %s (PID %s)\n' "$service" "$pid"
		else
			printf 'single-host: stopped owned %s (PID %s)\n' "$service" "$pid"
		fi
		rm -f -- "$file"
	else
		printf 'single-host: failed to stop owned %s (PID %s)\n' "$service" "$pid" >&2
		failed=1
	fi
}

stop_pid cyberfieldd
stop_pid sysbox-agent
stop_pid sysbox-api

container_file=$runtime_root/postgres.container
if [ -f "$container_file" ] && ! command -v docker >/dev/null 2>&1; then
	printf 'single-host: Docker CLI is required to verify PostgreSQL ownership\n' >&2
	failed=1
elif [ -f "$container_file" ]; then
	if [ -L "$container_file" ]; then
		printf 'single-host: refusing symbolic-link container ownership file\n' >&2
		failed=1
	else
		IFS="	" read -r id project service owner <"$container_file"
		if [ "$id" = pending ]; then
			if ids=$(docker ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=$service" --filter "label=io.cyberfield.single-host.owner=$owner" 2>/dev/null); then
				case "$ids" in
					"") rm -f -- "$container_file"; id= ;;
					*"
"*) printf 'single-host: refusing ambiguous pending PostgreSQL ownership\n' >&2; failed=1; id= ;;
					*) id=$ids ;;
				esac
			else
				printf 'single-host: cannot query pending PostgreSQL container; ownership record retained\n' >&2
				failed=1
				id=
			fi
		fi
		if [ -z "$id" ]; then
			:
		else
			actual_project=$(docker inspect -f '{{ index .Config.Labels "com.docker.compose.project" }}' "$id" 2>/dev/null || true)
			actual_service=$(docker inspect -f '{{ index .Config.Labels "com.docker.compose.service" }}' "$id" 2>/dev/null || true)
			actual_owner=$(docker inspect -f '{{ index .Config.Labels "io.cyberfield.single-host.owner" }}' "$id" 2>/dev/null || true)
			if [ "$project" != "$compose_project" ] || [ "$service" != postgres ] || [ "$actual_project" != "$project" ] || [ "$actual_service" != "$service" ] || [ "$actual_owner" != "$owner" ]; then
				printf 'single-host: refusing PostgreSQL container %s: identity mismatch\n' "$id" >&2
				failed=1
			elif docker stop "$id" >/dev/null && docker rm "$id" >/dev/null; then
				rm -f -- "$container_file"
				printf 'single-host: removed owned PostgreSQL container; volume retained\n'
			else
				failed=1
			fi
		fi
	fi
fi

if [ "$failed" -eq 0 ]; then
	rm -f -- "$runtime_root/cyberfield.env"
fi

exit "$failed"
