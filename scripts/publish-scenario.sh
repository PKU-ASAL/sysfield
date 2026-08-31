#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/.." && pwd -P)
env_file=${CYBERFIELD_COMPOSE_ENV_FILE:-$repo_root/deploy/compose/.env}

fail() { printf 'publish-scenario: %s\n' "$*" >&2; exit 1; }

directory=${1:-}
[ -n "$directory" ] || fail '用法: publish-scenario.sh <场景目录>'
[ -d "$directory" ] || fail "场景目录不存在: $directory"

# 1. 解析 API 地址与凭证：环境变量 → .env → 默认值
api=${API:-${CYBERFIELD_API_URL:-}}
token=${TOKEN:-${CYBERFIELD_ADMIN_TOKEN:-}}
cyberfield_home=
if [ -f "$env_file" ]; then
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in ''|'#'*) continue ;; esac
    key=${line%%=*}
    [ "$key" != "$line" ] || continue
    case "$key" in CYBERFIELD_*) ;; *) continue ;; esac
    case "$key" in *[!A-Z0-9_]*) continue ;; esac
    value=${line#*=}
    if [ "$key" = CYBERFIELD_API_URL ] && [ -z "$api" ]; then api=$value; fi
    if [ "$key" = CYBERFIELD_HOME ]; then cyberfield_home=$value; fi
  done <"$env_file"
fi
api=${api:-http://127.0.0.1:9880}
if [ -z "$token" ]; then
  token_file=${cyberfield_home:-/var/lib/cyberfield}/secrets/admin-token
  [ -r "$token_file" ] || fail "取不到管理员 token。已尝试: \$TOKEN、\$CYBERFIELD_ADMIN_TOKEN、$token_file"
  token=$(cat "$token_file")
fi
[ -n "$token" ] || fail '管理员 token 为空'

# 2. 本地结构校验（fail fast，不上传）
printf 'publish-scenario: 校验 %s\n' "$directory"
go run "$repo_root/cmd/cyberfield" scenario verify "$directory" || fail '结构校验未通过，未上传'

# 3. 本地镜像防呆：仅当引用本地镜像且目标非本机时拦截
if [ "${ALLOW_REMOTE_LOCAL_IMAGES:-}" != "1" ]; then
  topology=$directory/topology.hcl
  if [ -r "$topology" ] && grep -Eq '^[[:space:]]*kind[[:space:]]*=[[:space:]]*"(rootfs|qcow2)"' "$topology"; then
    host=$(printf '%s' "$api" | sed -e 's|^[a-z]*://||' -e 's|[:/].*$||')
    case "$host" in
      127.0.0.1|localhost|::1|0.0.0.0) ;;
      *)
        fail "此场景引用本地镜像文件（rootfs/qcow2），目标 $host 上的 Sysbox 读不到。
  解法一：在目标主机备好 assets/scenarios/<名>/images/
  解法二：改用 OCI 镜像（kind = \"oci\"）
  解法三：确认已备好后设 ALLOW_REMOTE_LOCAL_IMAGES=1 跳过此检查"
        ;;
    esac
  fi
fi

# 4. 上传（后端做全套语义校验 + digest 去重，重复发布幂等）
printf 'publish-scenario: 发布到 %s\n' "$api"
revision=$(go run "$repo_root/cmd/cyberfield" --api "$api" --admin-token "$token" \
  scenario publish "$directory") || fail '发布失败'

# 5. 输出
printf 'publish-scenario: revision %s\n' "$revision"
printf '下一步：在管理台「比赛」tab 用此 revision 建 challenge\n'
