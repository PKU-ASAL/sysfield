#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/.." && pwd -P)
compose_file=${CYBERFIELD_COMPOSE_FILE:-$repo_root/deploy/compose/compose.yaml}
env_file=${CYBERFIELD_COMPOSE_ENV_FILE:-$repo_root/deploy/compose/.env}

fail() { printf 'cyberfield-clean: %s\n' "$*" >&2; exit 1; }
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

for command in docker flock; do
  command -v "$command" >/dev/null 2>&1 || fail "required command not found: $command"
done
[ -f "$env_file" ] || fail "environment file not found: $env_file"
load_env
project=${CYBERFIELD_COMPOSE_PROJECT:-cyberfield-prod}
case "$project" in ''|*[!A-Za-z0-9_.-]*) fail 'Compose project name is invalid' ;; esac
deployment_id=${CYBERFIELD_DEPLOYMENT_ID:-}
[ -n "$deployment_id" ] || fail 'CYBERFIELD_DEPLOYMENT_ID is required'
lock_directory=$repo_root/data/runtime
mkdir -p "$lock_directory"
exec 9>"$lock_directory/compose-$project.lock"
flock -x 9
verify_project_ownership

# 停容器 + 删 volume（保留项目网络）
#
# 必须枚举全部 profile 并带 --remove-orphans：compose down 只处理「当前激活
# profile」里的服务，而本项目所有服务都在 profile 里（postgres 也在
# control-plane）。不带 profile 的 down 因此几乎什么都不删，把容器全留在运行中
# ——而它们的库、运行时状态与密钥已被下面的清理删掉，等于留下一堆对着空状态跑
# 的容器。observation（tetragon）是运维文档里让人单独起的，同样要清。
# --remove-orphans 兜住将来新增而这里忘了加的 profile。
docker compose --project-name "$project" --env-file "$env_file" --file "$compose_file" \
  --profile control-plane --profile ingress --profile observation \
  down -v --remove-orphans

# 清运行时状态与密钥。引擎资产（firecracker 二进制、内核）在 /var/cache/sysbox，
# 赛题镜像在 assets/scenarios/*/images/，均保留。借一次性容器清 root 属主的 runs/。
docker run --rm \
  -v /var/lib/sysbox:/mnt/sysbox:rw \
  -v /var/lib/cyberfield:/mnt/cyberfield:rw \
  alpine sh -c 'rm -rf /mnt/sysbox/state /mnt/sysbox/workspaces /mnt/sysbox/runs /mnt/sysbox/firecracker /mnt/sysbox/libvirt /mnt/cyberfield/secrets'

printf 'cyberfield-clean: removed containers, volumes, and runtime state\n'
