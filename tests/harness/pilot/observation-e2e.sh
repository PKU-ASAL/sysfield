#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/../../.." && pwd -P)
. "$script_dir/common.sh"

observation_dir=${CYBERFIELD_OBSERVATION_WORK_DIR:-$repo_root/data/runtime/observation}
events_file=${CYBERFIELD_OBSERVATION_EVENTS:-}
assignment_filter=${CYBERFIELD_OBSERVATION_ASSIGNMENT_ID:-}
mkdir -p "$observation_dir"

api_url=${CYBERFIELD_API_URL:-http://127.0.0.1:${CYBERFIELD_API_PORT:-9880}}
admin_token=${CYBERFIELD_ADMIN_TOKEN:-}
[ -n "$admin_token" ] || pilot_fail 'CYBERFIELD_ADMIN_TOKEN is required'

assignments_json=$observation_dir/assignments.json
observations_json=$observation_dir/observations.json
mapping_json=$observation_dir/mapping.json
matched_jsonl=$observation_dir/tetragon-matched.jsonl

curl -fsS --max-time 5 \
  -H "Authorization: Bearer $admin_token" \
  -H "Accept: application/json" \
  "$api_url/v1/admin/assignments" >"$assignments_json"

assignment_id=$(python3 - "$assignments_json" "$assignment_filter" <<'PY'
import json
import sys

path, requested = sys.argv[1], sys.argv[2]
with open(path, "r", encoding="utf-8") as stream:
    payload = json.load(stream)
assignments = payload.get("assignments", [])
if requested:
    for assignment in assignments:
        if assignment.get("id") == requested:
            print(requested)
            raise SystemExit(0)
    raise SystemExit("cyberfield-pilot: assignment not found: " + requested)
for assignment in assignments:
    if assignment.get("id"):
        print(assignment["id"])
        raise SystemExit(0)
raise SystemExit("cyberfield-pilot: no assignments available for observation check")
PY
)

curl -fsS --max-time 5 \
  -H "Authorization: Bearer $admin_token" \
  -H "Accept: application/json" \
  "$api_url/v1/admin/assignments/$assignment_id/observations" >"$observations_json"

python3 - "$observations_json" "$assignment_id" <<'PY'
import json
import sys

path, assignment_id = sys.argv[1], sys.argv[2]
with open(path, "r", encoding="utf-8") as stream:
    payload = json.load(stream)
observations = payload.get("observations", [])
if not observations:
    raise SystemExit("cyberfield-pilot: no observation sources for assignment " + assignment_id)
for source in observations:
    if not source.get("id") or not source.get("type") or not source.get("status") or not source.get("correlation_id"):
        raise SystemExit("cyberfield-pilot: incomplete observation metadata for assignment " + assignment_id)
    if source.get("external_ref", "").startswith("{"):
        raise SystemExit("cyberfield-pilot: observation external_ref looks like raw payload")
PY

if [ -n "$events_file" ]; then
  [ -f "$events_file" ] || pilot_fail "CYBERFIELD_OBSERVATION_EVENTS does not exist: $events_file"
  "$repo_root/tests/harness/observation/tetragon-map.sh" --assignment "$assignment_id" >"$mapping_json"
  "$repo_root/tests/harness/observation/tetragon-query.sh" --mapping "$mapping_json" --events "$events_file" >"$matched_jsonl"
  [ -s "$matched_jsonl" ] || pilot_fail "no Tetragon events matched assignment $assignment_id"
  printf 'cyberfield-pilot: observation query matched events for %s\n' "$assignment_id"
else
  printf 'cyberfield-pilot: observation metadata passed for %s; set CYBERFIELD_OBSERVATION_EVENTS for Tetragon JSONL query validation\n' "$assignment_id"
fi
