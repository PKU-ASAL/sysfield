#!/bin/sh
set -eu
umask 077

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/../.." && pwd -P)
runtime_root=${CYBERFIELD_SINGLE_HOST_RUNTIME:-$repo_root/data/runtime}
go_command=${CYBERFIELD_SINGLE_HOST_GO:-go}

postgres_test=TestInitializationRecoversThroughPostgresAndRiverWithoutPlaintextLeaks
sysbox_test=TestPrivilegedSandboxInitialization

"$script_dir/check.sh" runtime
env_file=$runtime_root/cyberfield.env
[ -f "$env_file" ] && [ ! -L "$env_file" ] || { printf 'single-host: runtime environment is unavailable or unsafe\n' >&2; exit 1; }
. "$env_file"
log_dir=$runtime_root/logs
mkdir -p -- "$log_dir"
chmod 700 "$log_dir"

has_action() {
	log=$1
	test_name=$2
	action=$3
	awk -v test_name="$test_name" -v action="$action" '
		index($0, "\"Test\":\"" test_name "\"") &&
		index($0, "\"Action\":\"" action "\"") { found=1 }
		END { exit !found }
	' "$log"
}

run_gate() {
	label=$1
	package=$2
	test_name=$3
	log=$4

	printf 'single-host: running %s gate (%s)\n' "$label" "$test_name"
	status=0
	"$go_command" test -json "$package" -run "^$test_name$" -count=1 >"$log" 2>&1 || status=$?
	chmod 600 "$log"
	cat "$log"

	if has_action "$log" "$test_name" skip; then
		printf 'single-host: %s was skipped; required gates must execute\n' "$test_name" >&2
		return 1
	fi
	if has_action "$log" "$test_name" fail; then
		printf 'single-host: %s failed\n' "$test_name" >&2
		return 1
	fi
	if [ "$status" -ne 0 ]; then
		printf 'single-host: %s test command exited with status %s\n' "$test_name" "$status" >&2
		return 1
	fi
	if ! has_action "$log" "$test_name" pass; then
		printf 'single-host: %s did not emit a PASS event\n' "$test_name" >&2
		return 1
	fi
	printf 'single-host: %s gate passed\n' "$label"
}

cd "$repo_root"
run_gate postgres-river ./tests/integration "$postgres_test" "$log_dir/postgres-river.json"
run_gate sysbox-ansible ./tests/e2e "$sysbox_test" "$log_dir/sysbox-ansible.json"
