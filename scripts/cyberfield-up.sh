#!/bin/sh
set -eu
umask 077

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/.." && pwd -P)
compose_file=${CYBERFIELD_COMPOSE_FILE:-$repo_root/deploy/compose/compose.yaml}
env_file=${CYBERFIELD_COMPOSE_ENV_FILE:-$repo_root/deploy/compose/.env}

fail() { printf 'cyberfield-up: %s\n' "$*" >&2; exit 1; }
load_env() {
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in ''|'#'*) continue ;; esac
    key=${line%%=*}
    [ "$key" != "$line" ] || fail "invalid environment line in $env_file"
    case "$key" in CYBERFIELD_*) ;; *) fail "unsupported environment key: $key" ;; esac
    case "$key" in *[!A-Z0-9_]*) fail "invalid environment key: $key" ;; esac
    value=${line#*=}
    export "$key=$value"
  done <"$env_file"
}
verify_project_ownership() {
  containers=$(docker ps -aq --filter "label=com.docker.compose.project=$project")
  for container in $containers; do
    actual=$(docker inspect -f '{{index .Config.Labels "io.cyberfield.deployment"}}' "$container" 2>/dev/null || true)
    [ "$actual" = "$deployment_id" ] || fail "Compose project $project contains a container from a different deployment"
  done
}

for command in docker flock id mkdir openssl python3 realpath stat wg; do
  command -v "$command" >/dev/null 2>&1 || fail "required command not found: $command"
done
docker compose version >/dev/null 2>&1 || fail 'Docker Compose v2 is required'
[ -e /dev/net/tun ] || fail '/dev/net/tun is unavailable; load the host tun module'
[ -f "$env_file" ] && [ ! -L "$env_file" ] || fail "environment file must be a regular non-symbolic file: $env_file"
env_mode=$(stat -c '%a' "$env_file" 2>/dev/null || true)
case "$env_mode" in 600|400) ;; *) fail "environment file contains secrets and must be mode 0600 or 0400: $env_file" ;; esac
env_owner=$(stat -c '%u' "$env_file" 2>/dev/null || true)
case "$env_owner" in 0|"$(id -u)") ;; *) fail "environment file must be owned by root or the current user: $env_file" ;; esac
load_env
project=${CYBERFIELD_COMPOSE_PROJECT:-cyberfield-prod}
case "$project" in ''|*[!A-Za-z0-9_.-]*) fail 'Compose project must contain only letters, digits, dot, underscore, or hyphen' ;; esac
deployment_id=${CYBERFIELD_DEPLOYMENT_ID:-}
[ -n "$deployment_id" ] || fail 'CYBERFIELD_DEPLOYMENT_ID is required'
lock_directory=$repo_root/data/runtime
mkdir -p "$lock_directory"
exec 9>"$lock_directory/compose-$project.lock"
flock -x 9
verify_project_ownership
cyberfield_home=${CYBERFIELD_HOME:-/var/lib/cyberfield}
case "$cyberfield_home" in /*) ;; *) fail 'CYBERFIELD_HOME must be absolute' ;; esac
secrets_dir=$cyberfield_home/secrets
mkdir -p "$secrets_dir"
chmod 700 "$secrets_dir"

ensure_secret() {
  file=$1
  shift
  if [ ! -s "$file" ]; then
    "$@" >"$file"
    chmod 600 "$file"
  fi
}

ensure_secret "$secrets_dir/postgres-password" openssl rand -hex 24
ensure_secret "$secrets_dir/master-key" openssl rand -base64 32
ensure_secret "$secrets_dir/admin-token" openssl rand -hex 32
ensure_secret "$secrets_dir/sysbox-token" openssl rand -hex 32
# ingress-agent 以 10002:10001 运行，私钥需归它所有(mode 600)。
# 公钥要在 chown 前从私钥派生——chown 后非 root 读不了私钥。
if [ ! -s "$secrets_dir/ingress-private.key" ]; then
  wg genkey >"$secrets_dir/ingress-private.key"
  chmod 600 "$secrets_dir/ingress-private.key"
fi
if [ ! -s "$secrets_dir/ingress-public.key" ]; then
  wg pubkey <"$secrets_dir/ingress-private.key" >"$secrets_dir/ingress-public.key"
  chmod 600 "$secrets_dir/ingress-public.key"
fi
# 非 root 无法直接 chown 到其它 uid，借一次性容器(以 root 运行)完成；幂等。
if [ "$(stat -c '%u' "$secrets_dir/ingress-private.key" 2>/dev/null || printf 0)" != "10002" ]; then
  docker run --rm -v "$secrets_dir:/secrets:rw" alpine chown 10002:10001 /secrets/ingress-private.key
fi

export CYBERFIELD_POSTGRES_PASSWORD=$(cat "$secrets_dir/postgres-password")
export CYBERFIELD_MASTER_KEY=$(cat "$secrets_dir/master-key")
export CYBERFIELD_ADMIN_TOKEN=$(cat "$secrets_dir/admin-token")
export CYBERFIELD_SYSBOX_TOKEN=$(cat "$secrets_dir/sysbox-token")
export CYBERFIELD_INGRESS_GATEWAY_PUBLIC_KEY=$(cat "$secrets_dir/ingress-public.key")

key_file=$secrets_dir/ingress-private.key
[ -f "$key_file" ] && [ ! -L "$key_file" ] || fail "WireGuard gateway private key must be a regular non-symbolic file: $key_file"
mode=$(stat -c '%a' "$key_file" 2>/dev/null || true)
case "$mode" in 600|640|400) ;; *) fail "WireGuard private key must be mode 0600, 0640, or 0400: $key_file" ;; esac

sysbox_url=${CYBERFIELD_SYSBOX_URL:-}
[ -n "$sysbox_url" ] || fail 'CYBERFIELD_SYSBOX_URL is required in the environment file'
sysbox_health_url=${CYBERFIELD_SYSBOX_HEALTH_URL:-$sysbox_url}
# host.docker.internal 只在容器内可解析；宿主机上的 prereq 需要真实网关 IP
case "$sysbox_health_url" in
  *host.docker.internal*)
    gateway=$(docker network inspect bridge --format '{{(index .IPAM.Config 0).Gateway}}' 2>/dev/null || true)
    [ -n "$gateway" ] && sysbox_health_url=$(printf '%s' "$sysbox_health_url" | sed "s/host\.docker\.internal/$gateway/g")
    ;;
esac
agent_id=${CYBERFIELD_SYSBOX_AGENT_ID:-cyberfield-single-host}
sysbox_source=${CYBERFIELD_SYSBOX_SOURCE_DIRECTORY:-}
[ -d "$sysbox_source" ] && [ ! -L "$sysbox_source" ] || fail "required Sysbox source directory is unavailable: $sysbox_source"
[ -d /var/cache/sysbox ] && [ ! -L /var/cache/sysbox ] || fail 'required Sysbox cache directory is unavailable: /var/cache/sysbox'
for path in \
  "/var/run/docker.sock" \
  "/var/run/libvirt/libvirt-sock" \
  "/var/cache/sysbox/tools/firecracker" \
  "$repo_root/assets/scenarios/test-mixed/images/rootfs.ext4" \
  "$repo_root/assets/scenarios/test-mixed/images/image.qcow2"; do
  [ -e "$path" ] && [ ! -L "$path" ] || fail "required Sysbox host capability is unavailable: $path"
done
[ -r /dev/kvm ] && [ -w /dev/kvm ] || fail '/dev/kvm must be readable and writable'
sh "$repo_root/scripts/compose/render-sysbox-config.sh"

docker compose --project-name "$project" --env-file "$env_file" --file "$compose_file" config >/dev/null \
  || fail 'Compose configuration validation failed'
printf 'cyberfield-up: starting project %s\n' "$project"
# Stop the long-running Agent before sysbox-register can rotate its secret.
# Compose starts it again only after the registration dependency completes.
docker compose --project-name "$project" --env-file "$env_file" --file "$compose_file" \
  --profile control-plane stop sysbox-agent
docker compose --project-name "$project" --env-file "$env_file" --file "$compose_file" \
  --profile control-plane --profile ingress up -d --build
verify_project_ownership

wait_healthy() {
  service=$1
  attempts=0
  id=''
  while [ "$attempts" -lt 60 ]; do
    id=$(docker compose --project-name "$project" --env-file "$env_file" --file "$compose_file" ps -q "$service" 2>/dev/null || true)
    if [ -n "$id" ]; then
      state=$(docker inspect -f '{{.State.Status}}' "$id" 2>/dev/null || true)
      health=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "$id" 2>/dev/null || true)
      if [ "$state" = running ] && [ "$health" = healthy ]; then return 0; fi
      if [ "$state" = exited ] || [ "$state" = dead ]; then
        docker compose --project-name "$project" --env-file "$env_file" --file "$compose_file" logs --tail 40 "$service" >&2 || true
        fail "$service exited before becoming healthy"
      fi
    fi
    attempts=$((attempts + 1)); sleep 2
  done
  docker compose --project-name "$project" --env-file "$env_file" --file "$compose_file" logs --tail 40 "$service" >&2 || true
  fail "$service did not become healthy within 120 seconds"
}

wait_healthy postgres
wait_healthy sysbox-api
wait_healthy sysbox-agent
wait_healthy ingress-agent
wait_healthy cyberfield-api
wait_healthy cyberfield-worker
CYBERFIELD_SYSBOX_URL="$sysbox_health_url" \
CYBERFIELD_SYSBOX_AGENT_ID="$agent_id" \
CYBERFIELD_PILOT_KVM_DEVICE=/dev/kvm \
CYBERFIELD_PILOT_FIRECRACKER_BINARY=/var/cache/sysbox/tools/firecracker \
CYBERFIELD_PILOT_FIRECRACKER_ROOTFS="$repo_root/assets/scenarios/test-mixed/images/rootfs.ext4" \
CYBERFIELD_PILOT_LIBVIRT_IMAGE="$repo_root/assets/scenarios/test-mixed/images/image.qcow2" \
  sh "$repo_root/tests/harness/pilot/heterogeneous-prereq.sh"
printf 'cyberfield-up: all services are healthy\n'
