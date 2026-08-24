#!/bin/sh
set -eu

usage() {
  cat >&2 <<'EOF'
usage: tetragon-query.sh --mapping mapping.json --events tetragon.jsonl [--node node-id]

Filters Tetragon JSONL by CyberField sandbox/node container mapping.
CyberField does not store raw events; this tool is an operator-side query helper.
EOF
}

mapping=
events=
node_filter=
while [ "$#" -gt 0 ]; do
  case "$1" in
    --mapping)
      [ "$#" -ge 2 ] || { usage; exit 2; }
      mapping=$2
      shift 2
      ;;
    --events)
      [ "$#" -ge 2 ] || { usage; exit 2; }
      events=$2
      shift 2
      ;;
    --node)
      [ "$#" -ge 2 ] || { usage; exit 2; }
      node_filter=$2
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      usage
      exit 2
      ;;
  esac
done

[ -n "$mapping" ] && [ -n "$events" ] || { usage; exit 2; }
[ -f "$mapping" ] || { printf 'tetragon-query: mapping file not found: %s\n' "$mapping" >&2; exit 1; }
[ -f "$events" ] || { printf 'tetragon-query: events file not found: %s\n' "$events" >&2; exit 1; }

python3 - "$mapping" "$events" "$node_filter" <<'PY'
import json
import sys

mapping_path, events_path, node_filter = sys.argv[1], sys.argv[2], sys.argv[3]

with open(mapping_path, "r", encoding="utf-8") as stream:
    mapping = json.load(stream)

sandbox_id = mapping.get("sandbox_id", "")
topology = mapping.get("topology", "")
generation = mapping.get("generation", 0)
nodes = []
for item in mapping.get("nodes", []):
    node_id = item.get("id", "")
    if node_filter and node_id != node_filter:
        continue
    ids = []
    if item.get("container_id"):
        ids.append(str(item["container_id"]))
    ids.extend(str(value) for value in item.get("container_ids", []) if value)
    for container_id in ids:
        nodes.append((node_id, container_id))

if not sandbox_id or not topology or generation < 1 or not nodes:
    raise SystemExit("tetragon-query: invalid or empty mapping")

def walk(value):
    if isinstance(value, dict):
        yield value
        for child in value.values():
            yield from walk(child)
    elif isinstance(value, list):
        for child in value:
            yield from walk(child)

def candidate_container_ids(event):
    out = set()
    for obj in walk(event):
        for key in ("container_id", "docker", "docker_id"):
            value = obj.get(key)
            if isinstance(value, str) and value:
                out.add(value)
        container = obj.get("container")
        if isinstance(container, dict):
            value = container.get("id")
            if isinstance(value, str) and value:
                out.add(value)
    return out

def matches(candidate, mapped):
    return candidate == mapped or candidate.startswith(mapped) or mapped.startswith(candidate)

with open(events_path, "r", encoding="utf-8") as stream:
    for line_number, line in enumerate(stream, 1):
        line = line.strip()
        if not line:
            continue
        try:
            event = json.loads(line)
        except json.JSONDecodeError as exc:
            raise SystemExit(f"tetragon-query: invalid JSONL at line {line_number}: {exc}") from exc
        candidates = candidate_container_ids(event)
        for node_id, mapped_container_id in nodes:
            if any(matches(candidate, mapped_container_id) for candidate in candidates):
                event["cyberfield"] = {
                    "sandbox_id": sandbox_id,
                    "generation": generation,
                    "topology": topology,
                    "node_id": node_id,
                    "container_id": mapped_container_id,
                }
                print(json.dumps(event, separators=(",", ":"), sort_keys=True))
                break
PY
