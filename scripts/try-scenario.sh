#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/.." && pwd -P)
env_file=${CYBERFIELD_COMPOSE_ENV_FILE:-$repo_root/deploy/compose/.env}

fail() { printf 'try-scenario: %s\n' "$*" >&2; exit 1; }

directory=${1:-}
[ -n "$directory" ] || fail '用法: try-scenario.sh <场景目录>'
[ -d "$directory" ] || fail "场景目录不存在: $directory"

# 解析 API 地址与凭证（与 publish-scenario.sh 同一套顺序）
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

# 1. 发布，拿 revision
printf 'try-scenario: 发布 %s\n' "$directory"
revision=$(API="$api" TOKEN="$token" sh "$script_dir/publish-scenario.sh" "$directory" \
  | sed -n 's/^publish-scenario: revision //p')
[ -n "$revision" ] || fail '未能取得 revision ID'
printf 'try-scenario: revision %s\n' "$revision"

# 2. 起一套沙箱
printf 'try-scenario: 起沙箱…\n'
sandbox_id=$(go run "$repo_root/cmd/cyberfield" --api "$api" --admin-token "$token" \
  scenario prepare "$revision" --instances 1 | head -1)
[ -n "$sandbox_id" ] || fail '未能起沙箱'
printf 'try-scenario: sandbox %s\n' "$sandbox_id"

# 3. 轮询状态。初始化与赛题 verification 由 river worker 自动驱动：
#    ready = 含 verification/services.yaml 在内的全部检查通过；quarantined = 失败。
timeout=${TRY_TIMEOUT_SECONDS:-900}
elapsed=0
state=
while [ "$elapsed" -lt "$timeout" ]; do
  state=$(go run "$repo_root/cmd/cyberfield" --api "$api" --admin-token "$token" \
    sandbox inspect "$sandbox_id" 2>/dev/null | cut -f2) || true
  case "$state" in
    ready|quarantined|destroy_failed) break ;;
  esac
  printf 'try-scenario: [%4ds] %s\n' "$elapsed" "${state:-查询中}"
  sleep 10
  elapsed=$((elapsed + 10))
done

# 4. 报告与处置
if [ "$state" = ready ]; then
  printf 'try-scenario: ✅ 赛题可用（初始化与 verification 全部通过）\n'
  printf 'try-scenario: 拆除沙箱 %s\n' "$sandbox_id"
  # CLI 没有 sandbox destroy 子命令，直接打端点。
  curl -fsS -X POST -H "Authorization: Bearer $token" "$api/v1/sandboxes/$sandbox_id/destroy" >/dev/null 2>&1 \
    || printf 'try-scenario: 自动拆除失败，请手动清理 %s\n' "$sandbox_id" >&2
  exit 0
fi

# 失败时保留沙箱——verification 挂了必须能进去排查。
printf 'try-scenario: ❌ 赛题未通过（最终状态: %s）\n' "${state:-超时}" >&2
printf 'try-scenario: 沙箱已保留供排查: %s\n' "$sandbox_id" >&2
printf '  查看状态: cyberfield --api %s sandbox inspect %s\n' "$api" "$sandbox_id" >&2
printf '  排查完拆除: curl -X POST -H "Authorization: Bearer <token>" %s/v1/sandboxes/%s/destroy\n' "$api" "$sandbox_id" >&2
exit 1
