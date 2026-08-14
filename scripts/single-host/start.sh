#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/../.." && pwd -P)
sysbox_root=${CYBERFIELD_SINGLE_HOST_SYSBOX_ROOT:-$repo_root/../sysbox}
runtime_root=${CYBERFIELD_SINGLE_HOST_RUNTIME:-$repo_root/data/runtime}
compose_file=$repo_root/deployments/compose/compose.yaml
compose_project=${CYBERFIELD_SINGLE_HOST_COMPOSE_PROJECT:-cyberfield-single-host}
sysbox_binary=${CYBERFIELD_SINGLE_HOST_SYSBOX_BINARY:-$runtime_root/bin/sysbox}
cyberfield_binary=${CYBERFIELD_SINGLE_HOST_CYBERFIELD_BINARY:-$runtime_root/bin/cyberfieldd}
check=$script_dir/check.sh
started=0

cleanup_failed_start() {
	status=$?
	if [ "$status" -ne 0 ] && [ "$started" -eq 1 ]; then
		CYBERFIELD_SINGLE_HOST_RUNTIME=$runtime_root CYBERFIELD_SINGLE_HOST_COMPOSE_PROJECT=$compose_project sh "$script_dir/stop.sh" >/dev/null 2>&1 || true
	fi
	exit "$status"
}
trap cleanup_failed_start EXIT HUP INT TERM

for ownership in cyberfield.env cyberfieldd.pid sysbox-api.pid sysbox-agent.pid postgres.container; do
	if [ -e "$runtime_root/$ownership" ] || [ -L "$runtime_root/$ownership" ]; then
		printf 'single-host: ownership state already exists: %s\n' "$runtime_root/$ownership" >&2
		exit 1
	fi
done
"$check"

mkdir -p "$repo_root/data/artifacts" "$repo_root/data/secrets" "$repo_root/data/ansible-runs" "$runtime_root/bin" "$runtime_root/sysbox/workspaces" "$runtime_root/sysbox/runs" "$runtime_root/logs"
chmod 700 "$repo_root/data/artifacts" "$repo_root/data/secrets" "$repo_root/data/ansible-runs" "$runtime_root" "$runtime_root/sysbox" "$runtime_root/sysbox/workspaces" "$runtime_root/sysbox/runs" "$runtime_root/logs"

if [ ! -x "$sysbox_binary" ]; then
	printf 'single-host: building Sysbox binary\n'
	(cd "$sysbox_root" && go build -o "$sysbox_binary" ./cmd/sysbox)
fi
if [ ! -x "$cyberfield_binary" ]; then
	printf 'single-host: building CyberField daemon\n'
	(cd "$repo_root" && go build -o "$cyberfield_binary" ./cmd/cyberfieldd)
fi

started=1
postgres_port=$("$check" port "${CYBERFIELD_SINGLE_HOST_POSTGRES_PORT:-5432}" 5532)
compose_owner=$(openssl rand -hex 16)
existing=$(docker ps -aq --filter "label=com.docker.compose.project=$compose_project" --filter "label=com.docker.compose.service=postgres" 2>/dev/null || true)
if [ -n "$existing" ]; then
	printf 'single-host: refusing existing PostgreSQL container without matching ownership record: %s\n' "$existing" >&2
	exit 1
fi
"$check" record-container pending "$compose_project" postgres "$compose_owner"
CYBERFIELD_SINGLE_HOST_OWNER=$compose_owner CYBERFIELD_POSTGRES_HOST_PORT=$postgres_port docker compose -p "$compose_project" -f "$compose_file" up -d postgres
postgres_id=$(docker compose -p "$compose_project" -f "$compose_file" ps -q postgres)
[ -n "$postgres_id" ] || { printf 'single-host: Compose did not return the PostgreSQL container ID\n' >&2; exit 1; }
postgres_project=$(docker inspect -f '{{ index .Config.Labels "com.docker.compose.project" }}' "$postgres_id")
postgres_service=$(docker inspect -f '{{ index .Config.Labels "com.docker.compose.service" }}' "$postgres_id")
postgres_owner=$(docker inspect -f '{{ index .Config.Labels "io.cyberfield.single-host.owner" }}' "$postgres_id")
[ "$postgres_project" = "$compose_project" ] && [ "$postgres_service" = postgres ] && [ "$postgres_owner" = "$compose_owner" ] || { printf 'single-host: PostgreSQL Compose identity mismatch\n' >&2; exit 1; }
"$check" record-container "$postgres_id" "$compose_project" postgres "$compose_owner"
attempt=0
until docker compose -p "$compose_project" -f "$compose_file" exec -T postgres pg_isready -U cyberfield -d cyberfield >/dev/null 2>&1; do
	attempt=$((attempt + 1)); [ "$attempt" -lt 31 ] || { printf 'single-host: PostgreSQL did not become ready\n' >&2; exit 1; }
	sleep 1
done
docker compose -p "$compose_project" -f "$compose_file" exec -T postgres sh -c "psql -U cyberfield -tAc \"SELECT 1 FROM pg_database WHERE datname='sysbox'\" | grep -q 1 || createdb -U cyberfield sysbox"

sysbox_port=$("$check" port "${CYBERFIELD_SINGLE_HOST_SYSBOX_PORT:-9876}" 9976)
cyberfield_port=$("$check" port "${CYBERFIELD_SINGLE_HOST_CYBERFIELD_PORT:-9880}" 9980)
sysbox_url=http://127.0.0.1:$sysbox_port
cyberfield_url=http://127.0.0.1:$cyberfield_port
sysbox_token=$(openssl rand -hex 24)
master_key=$(openssl rand -base64 32)
agent_id=${CYBERFIELD_SINGLE_HOST_AGENT_ID:-cyberfield-single-host}
database_url=${CYBERFIELD_SINGLE_HOST_DATABASE_URL:-postgres://cyberfield:cyberfield@127.0.0.1:$postgres_port/cyberfield?sslmode=disable}
sysbox_database_url=${CYBERFIELD_SINGLE_HOST_SYSBOX_DATABASE_URL:-postgres://cyberfield:cyberfield@127.0.0.1:$postgres_port/sysbox?sslmode=disable\&topology=\{topology\}}

cat >"$runtime_root/sysbox.yaml" <<EOF
version: 1
api:
  listen: "127.0.0.1:$sysbox_port"
  token: "$sysbox_token"
agent:
  lease:
    offline_after: 2m
    command_ttl: 30s
  policy:
    allowed_commands: [run_assigned, session_open, node_operation, cancel_command, guest_execution, guest_file_put]
    allow_guest_exec: true
    allow_guest_files: true
paths:
  home: "$runtime_root/sysbox"
  cache: "$runtime_root/sysbox/cache"
  workspaces_dir: "$runtime_root/sysbox/workspaces"
  runs_dir: "$runtime_root/sysbox/runs"
state:
  backend: "$sysbox_database_url"
providers:
  docker:
    enabled: true
  network:
    enabled: true
  firecracker:
    enabled: false
  libvirt:
    enabled: false
EOF
chmod 600 "$runtime_root/sysbox.yaml"

SYSBOX_API_TOKEN=$sysbox_token SYSBOX_STATE_BACKEND=$sysbox_database_url "$sysbox_binary" serve --config "$runtime_root/sysbox.yaml" >"$runtime_root/logs/sysbox-api.log" 2>&1 &
sysbox_pid=$!
"$check" record sysbox-api "$sysbox_pid" "$sysbox_binary serve"
attempt=0
until CYBERFIELD_SINGLE_HOST_HTTP_TOKEN=$sysbox_token "$check" http "$sysbox_url/v1/agents" 2>/dev/null; do
	attempt=$((attempt + 1)); [ "$attempt" -lt 31 ] || { printf 'single-host: Sysbox API did not become ready\n' >&2; exit 1; }
	sleep 1
done

identity=$runtime_root/sysbox/agent-identity.json
"$sysbox_binary" agent register --api "$sysbox_url" --token "$sysbox_token" --id "$agent_id" --name "CyberField single host" --capabilities docker,network --identity "$identity" >/dev/null
SYSBOX_API_TOKEN=$sysbox_token SYSBOX_STATE_BACKEND=$sysbox_database_url "$sysbox_binary" agent start --identity "$identity" --config "$runtime_root/sysbox.yaml" >"$runtime_root/logs/sysbox-agent.log" 2>&1 &
agent_pid=$!
"$check" record sysbox-agent "$agent_pid" "$sysbox_binary agent start"
attempt=0
until CYBERFIELD_SINGLE_HOST_HTTP_TOKEN=$sysbox_token "$check" agent "$sysbox_url" "$agent_id" 2>/dev/null; do
	attempt=$((attempt + 1)); [ "$attempt" -lt 31 ] || { printf 'single-host: Sysbox Agent inventory did not become ready\n' >&2; exit 1; }
	sleep 1
done

cat >"$runtime_root/cyberfield.env" <<EOF
CYBERFIELD_API_URL='$cyberfield_url'
CYBERFIELD_DATABASE_URL='$database_url'
CYBERFIELD_SYSBOX_URL='$sysbox_url'
CYBERFIELD_SYSBOX_AGENT_ID='$agent_id'
CYBERFIELD_SYSBOX_TOKEN='$sysbox_token'
SYSBOX_API_TOKEN='$sysbox_token'
CYBERFIELD_SECRET_MASTER_KEY='$master_key'
CYBERFIELD_SINGLE_HOST_COMPOSE_PROJECT='$compose_project'
CYBERFIELD_POSTGRES_HOST_PORT='$postgres_port'
EOF
chmod 600 "$runtime_root/cyberfield.env"

CYBERFIELD_DATABASE_URL=$database_url \
CYBERFIELD_SYSBOX_URL=$sysbox_url \
CYBERFIELD_SYSBOX_AGENT_ID=$agent_id \
CYBERFIELD_SYSBOX_TOKEN=$sysbox_token \
CYBERFIELD_LISTEN_ADDRESS=127.0.0.1:$cyberfield_port \
CYBERFIELD_ARTIFACT_DIRECTORY=$repo_root/data/artifacts \
CYBERFIELD_SECRET_DIRECTORY=$repo_root/data/secrets \
CYBERFIELD_SECRET_MASTER_KEY=$master_key \
CYBERFIELD_ANSIBLE_PLUGIN_DIRECTORY=$repo_root/packages/ansible-connection/src/cyberfield_ansible/plugins/connection \
CYBERFIELD_ANSIBLE_TEMP_DIRECTORY=$repo_root/data/ansible-runs \
"$cyberfield_binary" all >"$runtime_root/logs/cyberfieldd.log" 2>&1 &
cyberfield_pid=$!
"$check" record cyberfieldd "$cyberfield_pid" "$cyberfield_binary all"
attempt=0
until "$check" http "$cyberfield_url/v1/health" 2>/dev/null; do
	attempt=$((attempt + 1)); [ "$attempt" -lt 31 ] || { printf 'single-host: CyberField API did not become ready\n' >&2; exit 1; }
	sleep 1
done

printf 'single-host: ready\nCyberField: %s\nSysbox: %s\nRuntime: %s\n' "$cyberfield_url" "$sysbox_url" "$runtime_root"
trap - EXIT HUP INT TERM
