#!/bin/sh
set -eu
umask 077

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
"$check" no-process "$sysbox_binary serve --config $runtime_root/sysbox.yaml"
"$check" no-process "$sysbox_binary agent start --identity $runtime_root/sysbox/agent-identity.json"
"$check" no-process "$cyberfield_binary all"
"$check"

mkdir -p "$repo_root/data/artifacts" "$repo_root/data/secrets" "$repo_root/data/ansible-runs" "$runtime_root/bin" "$runtime_root/sysbox/workspaces" "$runtime_root/sysbox/runs" "$runtime_root/logs"
chmod 700 "$repo_root/data/artifacts" "$repo_root/data/secrets" "$repo_root/data/ansible-runs" "$runtime_root" "$runtime_root/sysbox" "$runtime_root/sysbox/workspaces" "$runtime_root/sysbox/runs" "$runtime_root/logs"

account_dir=$(getent passwd "$(id -u)" | cut -d: -f6)
[ -n "$account_dir" ] || { printf 'single-host: cannot resolve current account directory\n' >&2; exit 1; }
trusted_root=${CYBERFIELD_SINGLE_HOST_TRUSTED_ROOT:-$account_dir/.cyberfield-single-host}
case "$trusted_root" in /*) ;; *) printf 'single-host: trusted root must be absolute\n' >&2; exit 1 ;; esac
[ "$trusted_root" != / ] && [ ! -L "$trusted_root" ] || { printf 'single-host: refusing unsafe trusted root: %s\n' "$trusted_root" >&2; exit 1; }
plugin_root=$trusted_root/plugins/connection
plugin_binary=$plugin_root/cyberfield_sysbox.py
ansible_work_root=$trusted_root/ansible-runs
ansible_binary=$trusted_root/bin/ansible-playbook
install -d -m 0700 "$trusted_root" "$trusted_root/bin" "$trusted_root/plugins" "$plugin_root" "$ansible_work_root"

printf 'single-host: building current Sysbox and CyberField binaries\n'
(cd "$sysbox_root" && go build -o "$sysbox_binary" ./cmd/sysbox)
(cd "$repo_root" && go build -o "$cyberfield_binary" ./cmd/cyberfieldd)
ansible_source=${CYBERFIELD_SINGLE_HOST_ANSIBLE_SOURCE:-$(command -v ansible-playbook)}
plugin_source=$repo_root/packages/ansible-connection/src/cyberfield_ansible/plugins/connection/cyberfield_sysbox.py
install -m 0700 "$ansible_source" "$ansible_binary"
install -m 0600 "$plugin_source" "$plugin_binary"

for log in sysbox-api.log sysbox-agent.log cyberfieldd.log; do
	: >"$runtime_root/logs/$log"
	chmod 600 "$runtime_root/logs/$log"
done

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
sysbox_listen_address=${CYBERFIELD_SINGLE_HOST_SYSBOX_LISTEN_ADDRESS:-127.0.0.1}
sysbox_url=${CYBERFIELD_SINGLE_HOST_SYSBOX_URL:-http://$sysbox_listen_address:$sysbox_port}
cyberfield_url=http://127.0.0.1:$cyberfield_port
sysbox_token=$(openssl rand -hex 24)
master_key=$(openssl rand -base64 32)
agent_id=${CYBERFIELD_SINGLE_HOST_AGENT_ID:-cyberfield-single-host}
e2e_topology=${CYBERFIELD_SINGLE_HOST_E2E_TOPOLOGY:-cyberfield-gate}
e2e_node=${CYBERFIELD_SINGLE_HOST_E2E_NODE:-service}
database_url=${CYBERFIELD_SINGLE_HOST_DATABASE_URL:-postgres://cyberfield:cyberfield@127.0.0.1:$postgres_port/cyberfield?sslmode=disable}
sysbox_database_url=${CYBERFIELD_SINGLE_HOST_SYSBOX_DATABASE_URL:-postgres://cyberfield:cyberfield@127.0.0.1:$postgres_port/sysbox?sslmode=disable\&topology=\{topology\}}
heterogeneous=${CYBERFIELD_SINGLE_HOST_HETEROGENEOUS:-0}
firecracker_enabled=false
libvirt_enabled=false
firecracker_binary=${CYBERFIELD_SINGLE_HOST_FIRECRACKER_BINARY:-}
firecracker_kernel=${CYBERFIELD_SINGLE_HOST_FIRECRACKER_KERNEL:-}
firecracker_workdir=${CYBERFIELD_SINGLE_HOST_FIRECRACKER_WORKDIR:-$runtime_root/sysbox/firecracker}
agent_capabilities=docker,network,veth
case "$heterogeneous" in
0) ;;
1)
	[ -n "$firecracker_binary" ] || firecracker_binary=$(command -v firecracker)
	[ -x "$firecracker_binary" ] || { printf 'single-host: Firecracker binary is unavailable\n' >&2; exit 1; }
	[ -r "$firecracker_kernel" ] || { printf 'single-host: Firecracker kernel is unavailable\n' >&2; exit 1; }
	[ -r /dev/kvm ] && [ -w /dev/kvm ] || { printf 'single-host: /dev/kvm is unavailable\n' >&2; exit 1; }
	command -v virsh >/dev/null && virsh list --all >/dev/null || { printf 'single-host: libvirt is unavailable\n' >&2; exit 1; }
	command -v qemu-img >/dev/null || { printf 'single-host: qemu-img is unavailable\n' >&2; exit 1; }
	mkdir -p "$firecracker_workdir"
	chmod 700 "$firecracker_workdir"
	firecracker_enabled=true
	libvirt_enabled=true
	agent_capabilities=docker,network,tap,veth,firecracker,kvm,libvirt,guest-exec,guest-files
	;;
*) printf 'single-host: CYBERFIELD_SINGLE_HOST_HETEROGENEOUS must be 0 or 1\n' >&2; exit 1 ;;
esac

cat >"$runtime_root/sysbox.yaml" <<EOF
version: 1
api:
  listen: "$sysbox_listen_address:$sysbox_port"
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
    enabled: $firecracker_enabled
    binary: "$firecracker_binary"
    kernel: "$firecracker_kernel"
    workdir: "$firecracker_workdir"
  libvirt:
    enabled: $libvirt_enabled
EOF
chmod 600 "$runtime_root/sysbox.yaml"

SYSBOX_API_TOKEN=$sysbox_token SYSBOX_STATE_BACKEND=$sysbox_database_url nohup setsid "$sysbox_binary" serve --config "$runtime_root/sysbox.yaml" </dev/null >"$runtime_root/logs/sysbox-api.log" 2>&1 &
sysbox_pid=$!
"$check" record sysbox-api "$sysbox_pid" "$sysbox_binary serve"
attempt=0
until CYBERFIELD_SINGLE_HOST_HTTP_TOKEN=$sysbox_token "$check" http "$sysbox_url/v1/agents" 2>/dev/null; do
	attempt=$((attempt + 1)); [ "$attempt" -lt 31 ] || { printf 'single-host: Sysbox API did not become ready\n' >&2; exit 1; }
	sleep 1
done

identity=$runtime_root/sysbox/agent-identity.json
rm -f -- "$identity"
"$sysbox_binary" agent register --api "$sysbox_url" --token "$sysbox_token" --id "$agent_id" --name "CyberField single host" --capabilities "$agent_capabilities" --identity "$identity" >/dev/null
SYSBOX_API_TOKEN=$sysbox_token SYSBOX_STATE_BACKEND=$sysbox_database_url nohup setsid "$sysbox_binary" agent start --identity "$identity" --config "$runtime_root/sysbox.yaml" </dev/null >"$runtime_root/logs/sysbox-agent.log" 2>&1 &
agent_pid=$!
"$check" record sysbox-agent "$agent_pid" "$sysbox_binary agent start"
attempt=0
until CYBERFIELD_SINGLE_HOST_HTTP_TOKEN=$sysbox_token "$check" agent "$sysbox_url" "$agent_id" 2>/dev/null; do
	attempt=$((attempt + 1)); [ "$attempt" -lt 31 ] || { printf 'single-host: Sysbox Agent inventory did not become ready\n' >&2; exit 1; }
	sleep 1
done

cat >"$runtime_root/cyberfield.env" <<EOF
export CYBERFIELD_API_URL='$cyberfield_url'
export CYBERFIELD_DATABASE_URL='$database_url'
export CYBERFIELD_SYSBOX_URL='$sysbox_url'
export CYBERFIELD_SYSBOX_AGENT_ID='$agent_id'
export CYBERFIELD_SYSBOX_TOKEN='$sysbox_token'
export SYSBOX_API_TOKEN='$sysbox_token'
export CYBERFIELD_SECRET_MASTER_KEY='$master_key'
export CYBERFIELD_SINGLE_HOST_COMPOSE_PROJECT='$compose_project'
export CYBERFIELD_POSTGRES_HOST_PORT='$postgres_port'
export CYBERFIELD_TEST_DATABASE_URL='$database_url'
export CYBERFIELD_INITIALIZATION_E2E='1'
export CYBERFIELD_INITIALIZATION_E2E_SYSBOX_URL='$sysbox_url'
export CYBERFIELD_INITIALIZATION_E2E_SYSBOX_TOKEN='$sysbox_token'
export CYBERFIELD_INITIALIZATION_E2E_AGENT_ID='$agent_id'
export CYBERFIELD_INITIALIZATION_E2E_TOPOLOGY='$e2e_topology'
export CYBERFIELD_INITIALIZATION_E2E_NODE='$e2e_node'
export CYBERFIELD_INITIALIZATION_E2E_TRUSTED_ROOT='$trusted_root'
export CYBERFIELD_ANSIBLE_PLAYBOOK='$ansible_binary'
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
CYBERFIELD_ANSIBLE_PLUGIN_DIRECTORY=$plugin_root \
CYBERFIELD_ANSIBLE_TEMP_DIRECTORY=$ansible_work_root \
CYBERFIELD_ANSIBLE_PLAYBOOK=$ansible_binary \
nohup setsid "$cyberfield_binary" all </dev/null >"$runtime_root/logs/cyberfieldd.log" 2>&1 &
cyberfield_pid=$!
"$check" record cyberfieldd "$cyberfield_pid" "$cyberfield_binary all"
attempt=0
until "$check" http "$cyberfield_url/v1/health" 2>/dev/null; do
	attempt=$((attempt + 1)); [ "$attempt" -lt 31 ] || { printf 'single-host: CyberField API did not become ready\n' >&2; exit 1; }
	sleep 1
done

printf 'single-host: ready\nCyberField: %s\nSysbox: %s\nRuntime: %s\n' "$cyberfield_url" "$sysbox_url" "$runtime_root"
trap - EXIT HUP INT TERM
