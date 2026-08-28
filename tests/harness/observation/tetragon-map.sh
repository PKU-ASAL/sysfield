#!/bin/sh
set -eu

usage() {
  cat >&2 <<'EOF'
usage: tetragon-map.sh --assignment assignment-id

Builds a CyberField-to-Tetragon container mapping for one assignment.
CyberField provides sandbox/node metadata; Sysbox provides runtime container IDs.
Raw Tetragon events remain outside CyberField.

Required environment:
  CYBERFIELD_API_URL
  CYBERFIELD_ADMIN_TOKEN
  CYBERFIELD_SYSBOX_URL
  CYBERFIELD_SYSBOX_TOKEN
EOF
}

assignment_id=
while [ "$#" -gt 0 ]; do
  case "$1" in
    --assignment)
      [ "$#" -ge 2 ] || { usage; exit 2; }
      assignment_id=$2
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

[ -n "$assignment_id" ] || { usage; exit 2; }

: "${CYBERFIELD_API_URL:?tetragon-map: CYBERFIELD_API_URL is required}"
: "${CYBERFIELD_ADMIN_TOKEN:?tetragon-map: CYBERFIELD_ADMIN_TOKEN is required}"
: "${CYBERFIELD_SYSBOX_URL:?tetragon-map: CYBERFIELD_SYSBOX_URL is required}"
: "${CYBERFIELD_SYSBOX_TOKEN:?tetragon-map: CYBERFIELD_SYSBOX_TOKEN is required}"

python3 - "$assignment_id" "$CYBERFIELD_API_URL" "$CYBERFIELD_ADMIN_TOKEN" "$CYBERFIELD_SYSBOX_URL" "$CYBERFIELD_SYSBOX_TOKEN" <<'PY'
import json
import subprocess
import sys

assignment_id, api_url, admin_token, sysbox_url, sysbox_token = sys.argv[1:6]


def trim_url(value):
    return value.rstrip("/")


api_url = trim_url(api_url)
sysbox_url = trim_url(sysbox_url)


def get_json(url, token, extra_headers=None):
    args = [
        "curl",
        "-fsS",
        "--max-time",
        "5",
        "-H",
        f"Authorization: Bearer {token}",
        "-H",
        "Accept: application/json",
    ]
    for header in extra_headers or []:
        args.extend(["-H", header])
    args.append(url)
    try:
        raw = subprocess.check_output(args, text=True)
    except subprocess.CalledProcessError as exc:
        raise SystemExit(f"tetragon-map: request failed: {url}") from exc
    try:
        return json.loads(raw)
    except json.JSONDecodeError as exc:
        raise SystemExit(f"tetragon-map: invalid JSON from {url}: {exc}") from exc


assignments_payload = get_json(f"{api_url}/v1/admin/assignments", admin_token)
assignments = assignments_payload.get("assignments", [])
assignment = next((item for item in assignments if item.get("id") == assignment_id), None)
if assignment is None:
    raise SystemExit(f"tetragon-map: assignment not found: {assignment_id}")

sandbox_id = assignment.get("sandbox_id")
if not sandbox_id:
    raise SystemExit(f"tetragon-map: assignment has no sandbox_id: {assignment_id}")

sandbox = get_json(f"{api_url}/v1/sandboxes/{sandbox_id}", admin_token)
room = get_json(f"{api_url}/v1/admin/rooms/{assignment_id}", admin_token)

generation = assignment.get("sandbox_generation") or sandbox.get("generation")
try:
    generation = int(generation)
except (TypeError, ValueError) as exc:
    raise SystemExit(f"tetragon-map: sandbox generation unavailable: {sandbox_id}") from exc
if generation < 1:
    raise SystemExit(f"tetragon-map: sandbox generation unavailable: {sandbox_id}")

topology = f"cf-{sandbox_id}-g{generation}"
node_items = room.get("topology", {}).get("nodes", [])
node_ids = []
for node in node_items:
    node_id = node.get("id") if isinstance(node, dict) else None
    if isinstance(node_id, str) and node_id:
        node_ids.append(node_id)
if not node_ids:
    raise SystemExit(f"tetragon-map: room has no topology nodes: {assignment_id}")


def extract_container_id(resource):
    attrs = resource.get("attributes", {})
    if not isinstance(attrs, dict):
        return ""
    for key in ("container_id", "runtime_id", "docker_id", "containerID", "containerId"):
        value = attrs.get(key)
        if isinstance(value, str) and value:
            return value
    container = attrs.get("container")
    if isinstance(container, dict):
        value = container.get("id")
        if isinstance(value, str) and value:
            return value
    docker = attrs.get("docker")
    if isinstance(docker, dict):
        value = docker.get("id")
        if isinstance(value, str) and value:
            return value
    return ""


nodes = []
sysbox_headers = [
    "X-Sysbox-User: cyberfield",
    "X-Sysbox-Roles: admin",
]
for node_id in node_ids:
    resource = get_json(
        f"{sysbox_url}/v1/topologies/{topology}/nodes/{node_id}",
        sysbox_token,
        sysbox_headers,
    )
    container_id = extract_container_id(resource)
    if not container_id:
        raise SystemExit(f"tetragon-map: container id unavailable for node {node_id} in topology {topology}")
    nodes.append({"id": node_id, "container_id": container_id})

mapping = {
    "assignment_id": assignment_id,
    "sandbox_id": sandbox_id,
    "generation": generation,
    "topology": topology,
    "nodes": nodes,
}
print(json.dumps(mapping, separators=(",", ":"), sort_keys=True))
PY
