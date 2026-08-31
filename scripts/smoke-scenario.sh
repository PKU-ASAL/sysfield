#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
repo_root=$(CDPATH= cd -- "$script_dir/.." && pwd -P)
env_file=${CYBERFIELD_COMPOSE_ENV_FILE:-$repo_root/deploy/compose/.env}

fail() { printf 'smoke-scenario: %s\n' "$*" >&2; exit 1; }

directory=${1:-}
[ -n "$directory" ] || fail '用法: smoke-scenario.sh <场景目录>'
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
printf 'smoke-scenario: 发布 %s\n' "$directory"
revision=$(API="$api" TOKEN="$token" sh "$script_dir/publish-scenario.sh" "$directory" \
  | sed -n 's/^publish-scenario: revision //p')
[ -n "$revision" ] || fail '未能取得 revision ID'
printf 'smoke-scenario: revision %s\n' "$revision"

# 2. 起一套沙箱
printf 'smoke-scenario: 起沙箱…\n'
sandbox_id=$(go run "$repo_root/cmd/cyberfield" --api "$api" --admin-token "$token" \
  scenario prepare "$revision" --instances 1 | head -1)
[ -n "$sandbox_id" ] || fail '未能起沙箱'
printf 'smoke-scenario: sandbox %s\n' "$sandbox_id"

# 3. 轮询沙箱状态。
#
#    覆盖范围（重要）：沙箱的 verifying 阶段跑的是 InitializationVerifier
#    → ValueVerifier.VerifyEnvironment，只校验 initialization/manifest.yaml
#    里声明的生成值（flag/canary 摘要）。赛题自己的 verification/services.yaml
#    （服务存活 + 网络隔离检查）走的是 scenarioverify.Verifier，只在竞赛准备
#    工作流的 StageVerifying 由 Runner.VerifyServices/VerifyNetwork 调用。
#    两套同名不同物，所以：沙箱 ready ≠ 赛题服务检查通过。
timeout=${SMOKE_TIMEOUT_SECONDS:-900}
elapsed=0
state=
while [ "$elapsed" -lt "$timeout" ]; do
  state=$(go run "$repo_root/cmd/cyberfield" --api "$api" --admin-token "$token" \
    sandbox inspect "$sandbox_id" 2>/dev/null | cut -f2) || true
  case "$state" in
    ready|quarantined|destroy_failed|destroyed) break ;;
  esac
  printf 'smoke-scenario: [%4ds] %s\n' "$elapsed" "${state:-查询中}"
  sleep 10
  elapsed=$((elapsed + 10))
done

# 4. 报告与处置
#
#    成功后不拆除沙箱：沙箱 ID 由 revision 决定性生成（<revision>-001），而
#    destroyed 的行永不删除，拆掉就等于永久烧掉该 revision 的冒烟额度。
#    revision 是内容寻址的，所以「该 revision 的沙箱达到过 ready」是永久事实：
#    改了赛题会产生新 revision、新沙箱 ID，自然重新冒烟。
if [ "$state" = ready ]; then
  printf 'smoke-scenario: ✅ 冒烟通过——可 provision，初始化与生成值校验成功\n'
  printf 'smoke-scenario: ⚠️  本冒烟不含赛题 verification/services.yaml 的服务存活与网络隔离检查；\n'
  printf '                 那些在比赛 prepare 的 verifying 阶段才执行。\n'
  printf 'smoke-scenario: 沙箱保留: %s（拆除会烧掉此 revision 的冒烟额度）\n' "$sandbox_id"
  printf '  需要回收资源时: curl -X POST -H "Authorization: Bearer <token>" %s/v1/sandboxes/%s/destroy\n' "$api" "$sandbox_id"
  printf '  或整体清理: make clean\n'
  exit 0
fi

if [ "$state" = destroyed ]; then
  printf 'smoke-scenario: ⚠️  沙箱 %s 处于 destroyed——此 revision 的冒烟额度已用过。\n' "$sandbox_id" >&2
  printf '  沙箱 ID 由 revision 决定性生成，且 destroyed 的行不会删除。\n' >&2
  printf '  修改赛题内容会产生新 revision，即可重新冒烟。\n' >&2
  exit 1
fi

# 失败时保留沙箱——挂了必须能进去排查。
printf 'smoke-scenario: ❌ 冒烟未通过（最终状态: %s）\n' "${state:-超时}" >&2
printf 'smoke-scenario: 沙箱已保留供排查: %s\n' "$sandbox_id" >&2
printf '  查看状态: cyberfield --api %s sandbox inspect %s\n' "$api" "$sandbox_id" >&2
printf '  排查完拆除: curl -X POST -H "Authorization: Bearer <token>" %s/v1/sandboxes/%s/destroy\n' "$api" "$sandbox_id" >&2
exit 1
