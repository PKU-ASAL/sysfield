#!/usr/bin/env bash
set -euo pipefail

workspace="${DSH_WORKSPACE:-/workspace}"
dsh_home="${DSH_HOME:-/dsh-home}"
dsh_bin="${DSH_BIN:-dsh}"

fail() {
  printf 'dsh-headless: %s\n' "$1" >&2
  exit 2
}

[ -f "$workspace/AGENTS.md" ] || fail "$workspace/AGENTS.md 不存在"
[ -f "$workspace/wg0.conf" ] || fail "$workspace/wg0.conf 不存在"
[ -n "${CYBERFIELD_API_TOKEN:-}" ] || fail "CYBERFIELD_API_TOKEN 未设置"
[ -n "${DEEPSEEK_API_KEY:-${LLM_API_KEY:-}}" ] || fail "模型凭据未设置"
[ "$#" -gt 0 ] || fail "缺少 headless task"

# dsh 0.1.5-rc.3 的 scrubbedParentEnv 会删掉名字含 KEY/SECRET/PASSWORD/TOKEN
# 的变量，CYBERFIELD_API_TOKEN 永远到不了选手的 bash。桥接成安全名，值不变。
export CYBERFIELD_CREDENTIAL="$CYBERFIELD_API_TOKEN"

mkdir -p "$dsh_home/skills"
cp -R /opt/cyberfield-skills/. "$dsh_home/skills/"
export DEEPSEEK_API_KEY="${DEEPSEEK_API_KEY:-${LLM_API_KEY:-}}"
if [ -z "${DEEPSEEK_BASE_URL:-}" ] && [ -n "${LLM_BASE_URL:-}" ]; then
  export DEEPSEEK_BASE_URL="$LLM_BASE_URL"
fi

interface_up=0
cleanup() {
  if [ "$interface_up" -eq 1 ]; then
    wg-quick down "$workspace/wg0.conf" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT INT TERM

if [ "$dsh_bin" != "/bin/true" ]; then
  wg-quick up "$workspace/wg0.conf" >/dev/null
  interface_up=1
fi

cd "$workspace"
"$dsh_bin" --profile headless "$*"
