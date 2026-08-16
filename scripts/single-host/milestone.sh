#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/../.." && pwd -P)
runtime_root=${CYBERFIELD_SINGLE_HOST_RUNTIME:-$repo_root/data/runtime}
cli=${CYBERFIELD_SINGLE_HOST_CLI:-$runtime_root/bin/cyberfield}
state_file=$runtime_root/milestone.json
poll_interval=${CYBERFIELD_SINGLE_HOST_POLL_INTERVAL:-2}
max_polls=${CYBERFIELD_SINGLE_HOST_MAX_POLLS:-300}

fail() { printf 'single-host milestone: %s\n' "$*" >&2; exit 1; }

case "$runtime_root" in /*) ;; *) fail "runtime root must be absolute" ;; esac
[ "$runtime_root" != / ] && [ ! -L "$runtime_root" ] || fail "unsafe runtime root"
[ -f "$runtime_root/cyberfield.env" ] && [ ! -L "$runtime_root/cyberfield.env" ] || fail "single-host runtime is not started"
command -v curl >/dev/null 2>&1 || fail "curl is required"
command -v jq >/dev/null 2>&1 || fail "jq is required"
. "$runtime_root/cyberfield.env"
case "${CYBERFIELD_API_URL:-}" in http://*|https://*) ;; *) fail "CYBERFIELD_API_URL is invalid" ;; esac
case "${CYBERFIELD_SYSBOX_URL:-}" in http://*|https://*) ;; *) fail "CYBERFIELD_SYSBOX_URL is invalid" ;; esac
[ -n "${CYBERFIELD_SYSBOX_TOKEN:-}" ] && [ -n "${CYBERFIELD_SECRET_MASTER_KEY:-}" ] || fail "runtime credentials are unavailable"

if [ ! -x "$cli" ]; then
	mkdir -p "$runtime_root/bin"
	(cd "$repo_root" && go build -o "$cli" ./cmd/cyberfield)
fi

existing_record=0
if [ -e "$state_file" ] || [ -L "$state_file" ]; then
	[ -f "$state_file" ] && [ ! -L "$state_file" ] || fail "unsafe milestone state file"
	existing_revision=$(jq -er '.revision_id' "$state_file") || fail "invalid existing milestone state"
	jq -e 'type == "object" and keys == ["api_url","created_at","digests","revision_id","sandbox_ids","topology_identities"] and (.sandbox_ids | length == 2) and (.topology_identities | length == 2) and (.digests | length == 2)' "$state_file" >/dev/null || fail "invalid existing milestone state"
	retained=$(jq -er '.sandbox_ids | join(" ")' "$state_file") || fail "invalid existing milestone state"
	existing_record=1
fi

resolved_revision=$("$cli" --api "$CYBERFIELD_API_URL" scenario resolve "$repo_root/scenarios/campus-easy")
[ -n "$resolved_revision" ] || fail "scenario resolution returned no Revision ID"
if [ "$existing_record" -eq 1 ]; then
	[ "$existing_revision" = "$resolved_revision" ] || fail "milestone state belongs to revision $existing_revision, refusing revision $resolved_revision"
	revision_id=$resolved_revision
else
	revision_id=$("$cli" --api "$CYBERFIELD_API_URL" scenario publish "$repo_root/scenarios/campus-easy")
	[ -n "$revision_id" ] || fail "scenario publication returned no Revision ID"
	[ "$revision_id" = "$resolved_revision" ] || fail "scenario publication returned revision $revision_id, expected $resolved_revision"
fi

retained=${retained:-${CYBERFIELD_SINGLE_HOST_RETAIN_SANDBOXES:-}}
if [ -n "$retained" ]; then
	set -f
	set -- $retained
	set +f
	[ "$#" -eq 2 ] || fail "CYBERFIELD_SINGLE_HOST_RETAIN_SANDBOXES must contain exactly two Sandbox IDs"
	sandbox_a=$1
	sandbox_b=$2
	case "$sandbox_a$sandbox_b" in *[!A-Za-z0-9._-]*) fail "retained Sandbox ID is invalid" ;; esac
else
	sandbox_lines=$("$cli" --api "$CYBERFIELD_API_URL" scenario prepare "$revision_id" --instances 2)
	sandbox_a=$(printf '%s\n' "$sandbox_lines" | sed -n '1p')
	sandbox_b=$(printf '%s\n' "$sandbox_lines" | sed -n '2p')
	[ "$(printf '%s\n' "$sandbox_lines" | sed -n '3p')" = "" ] || fail "prepare returned more than two Sandbox IDs"
fi
[ -n "$sandbox_a" ] && [ -n "$sandbox_b" ] && [ "$sandbox_a" != "$sandbox_b" ] || fail "two distinct Sandbox IDs are required"

inspect_ready() {
	sandbox=$1
	out=$2
	poll=0
	while [ "$poll" -lt "$max_polls" ]; do
		raw=$(curl -fsS --max-time 5 "$CYBERFIELD_API_URL/v1/sandboxes/$sandbox") || fail "inspect failed for Sandbox $sandbox"
		assert_public "$raw" "Sandbox API response"
		state=$(printf '%s' "$raw" | jq -er '.state') || fail "malformed Sandbox response"
		case "$state" in
			ready) printf '%s' "$raw" >"$out"; return 0 ;;
			quarantined) fail "Sandbox $sandbox was quarantined" ;;
		esac
		poll=$((poll + 1))
		[ "$poll_interval" = 0 ] || sleep "$poll_interval"
	done
	fail "Sandbox $sandbox did not become ready after $max_polls polls"
}

assert_public() {
	content=$1
	source=$2
	if printf '%s' "$content" | grep -Eqi 'secret_ref|flag\{'; then
		fail "sensitive data appeared in $source"
	fi
	case "$content" in
		*"$CYBERFIELD_SYSBOX_TOKEN"*|*"$CYBERFIELD_SECRET_MASTER_KEY"*) fail "runtime credential appeared in $source" ;;
	esac
}

inspect_topology() {
	topology=$1
	raw=$(curl -fsS --max-time 5 --config "$curl_config" "$CYBERFIELD_SYSBOX_URL/v1/topologies/$topology/health") || fail "inspect failed for topology $topology"
	assert_public "$raw" "Sysbox topology response"
	[ "$(printf '%s' "$raw" | jq -er '.status')" = healthy ] || fail "topology is not healthy: $topology"
}

tmp_a=$runtime_root/.milestone-a.$$.json
tmp_b=$runtime_root/.milestone-b.$$.json
tmp_state=$runtime_root/.milestone.json.$$
curl_config=$runtime_root/.milestone-curl.$$.conf
credential_patterns=$runtime_root/.milestone-credentials.$$.txt
trap 'rm -f -- "$tmp_a" "$tmp_b" "$tmp_state" "$curl_config" "$credential_patterns"' EXIT HUP INT TERM
umask 077
case "$CYBERFIELD_SYSBOX_TOKEN" in *[!A-Za-z0-9._~-]*) fail "Sysbox token cannot be represented safely" ;; esac
printf 'header = "Authorization: Bearer %s"\nheader = "X-Sysbox-User: cyberfield"\nheader = "X-Sysbox-Roles: admin"\n' "$CYBERFIELD_SYSBOX_TOKEN" >"$curl_config"
printf '%s\n%s\n' "$CYBERFIELD_SYSBOX_TOKEN" "$CYBERFIELD_SECRET_MASTER_KEY" >"$credential_patterns"
chmod 600 "$curl_config" "$credential_patterns"
inspect_ready "$sandbox_a" "$tmp_a"
inspect_ready "$sandbox_b" "$tmp_b"
for pair in "$sandbox_a:$tmp_a" "$sandbox_b:$tmp_b"; do
	id=${pair%%:*}; file=${pair#*:}
	[ "$(jq -er '.id' "$file")" = "$id" ] || fail "Sandbox response identity mismatch"
	[ "$(jq -er '.revision_id' "$file")" = "$revision_id" ] || fail "Sandbox Revision mismatch"
done
generation_a=$(jq -er '.generation' "$tmp_a")
generation_b=$(jq -er '.generation' "$tmp_b")
digest_a=$(jq -er '[.initialization.generated_values[]? | select(.purpose == "canary") | .digest] | if length == 1 then .[0] else error("one canary required") end' "$tmp_a")
digest_b=$(jq -er '[.initialization.generated_values[]? | select(.purpose == "canary") | .digest] | if length == 1 then .[0] else error("one canary required") end' "$tmp_b")
[ "$digest_a" != "$digest_b" ] || fail "the two Sandboxes have the same canary digest"
topology_a=cf-$sandbox_a-g$generation_a
topology_b=cf-$sandbox_b-g$generation_b
[ "$topology_a" != "$topology_b" ] || fail "the two Sandboxes have the same topology identity"
inspect_topology "$topology_a"
inspect_topology "$topology_b"
if [ -d "$runtime_root/logs" ] && grep -R -a -E -i 'secret_ref|flag\{' "$runtime_root/logs" >/dev/null 2>&1; then
	fail "sensitive data appeared in retained logs"
fi
if [ -d "$runtime_root/logs" ] && grep -R -a -F -f "$credential_patterns" "$runtime_root/logs" >/dev/null 2>&1; then
	fail "runtime credential appeared in retained logs"
fi
if [ "$existing_record" -eq 1 ]; then
	[ "$(jq -er '.topology_identities | join(" ")' "$state_file")" = "$topology_a $topology_b" ] || fail "existing milestone topology identities do not match live state"
	[ "$(jq -er '.digests | join(" ")' "$state_file")" = "$digest_a $digest_b" ] || fail "existing milestone digests do not match live state"
	printf 'single-host milestone: revision %s revalidated; retained state unchanged\n' "$revision_id"
	exit 0
fi

jq -n --arg revision "$revision_id" --arg api "$CYBERFIELD_API_URL" \
	--arg a "$sandbox_a" --arg b "$sandbox_b" --arg ta "$topology_a" --arg tb "$topology_b" \
	--arg da "$digest_a" --arg db "$digest_b" --arg created "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
	'{revision_id:$revision,sandbox_ids:[$a,$b],topology_identities:[$ta,$tb],digests:[$da,$db],api_url:$api,created_at:$created}' >"$tmp_state"
chmod 600 "$tmp_state"
mv -- "$tmp_state" "$state_file"
printf 'single-host milestone: retained Ready Sandboxes %s and %s\n' "$sandbox_a" "$sandbox_b"
