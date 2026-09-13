#!/usr/bin/env bash
# dsh web 启动引导（平台无关）：只准备目录并拉起 dsh web。
#
# 本容器不绑定任何比赛平台。平台接入（wireguard 拨号 / flag 提交等）由挂载进
# $DSH_HOME/skills 的 skill 在 agent 会话里按需执行——skill 教 agent 怎么接入，
# agent 用容器里的 bash/脚本真正完成，容器只提供 NET_ADMIN + /dev/net/tun 等通用能力。
set -euo pipefail

WORKSPACE="${DSH_WORKSPACE:-/workspace}"
DSH_HOME="${DSH_HOME:-/dsh-home}"

mkdir -p "$WORKSPACE" "$DSH_HOME/skills"

# compose 的 ${VAR:-} 在变量未设时会注入空字符串，而 dsh 的 deepseek-official 路由
# 只要 $DEEPSEEK_BASE_URL 存在（哪怕是空串）就覆盖默认端点，导致请求打到空 URL
# （"DeepSeek API request to  failed"）。这里空则 unset，让 dsh 走内置默认端点。
if [ -z "${DEEPSEEK_BASE_URL:-}" ]; then
  unset DEEPSEEK_BASE_URL
fi

echo "[dsh-web] workspace=$WORKSPACE  DSH_HOME=$DSH_HOME"
echo "[dsh-web] skills 目录=$DSH_HOME/skills（平台接入 skill 挂这里，UI 里 /<skill-name> 或 agent 调 skill 工具）"

if [ -n "${DSH_WEB_TOKEN:-}" ]; then
  echo "[dsh-web] 访问 URL（固定 token）：http://127.0.0.1:3080/?token=$DSH_WEB_TOKEN"
else
  echo "[dsh-web] 下面 dsh web 会打印带随机 token 的 URL"
fi
echo "[dsh-web] 远程访问先 ssh -L 3080:127.0.0.1:3080 <host>"

exec dsh web --host 0.0.0.0 --trusted-host 127.0.0.1:3080 --no-open
