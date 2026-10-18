#!/bin/sh
# common/bootstrap.sh — 通用模式 A bootstrap（所有业务节点共用骨架）
# 环境变量（由 provisioner exec 渲染进 /opt/env 后此脚本读取）：
#   NODE_NAME  SELF_IP  SERVICE_CMD（要启动的服务命令行，分号分隔）
# 行为：确认配置已渲染 → 启动服务（后台）→（可选）等待就绪并 seed → wait
set -e
ENVF=/opt/env
[ -f "$ENVF" ] && . "$ENVF"

log(){ echo "[bootstrap:$NODE_NAME] $*"; }

if [ "$1" = "--render-only" ]; then log "render-only pass (provisioner 阶段已渲染)"; exit 0; fi

log "starting service: $SERVICE_CMD"
# SERVICE_CMD 内 ';' 分隔多条命令，逐条后台启动
OLDIFS="$IFS"; IFS=';'
for cmd in $SERVICE_CMD; do
  IFS="$OLDIFS"
  [ -n "$cmd" ] && sh -c "$cmd" &
done
IFS="$OLDIFS"

# 可选：就绪后种子（/opt/seed.sh 由节点专属 file 下发，存在才执行）
if [ -x /opt/seed.sh ]; then
  ( /opt/seed.sh && touch /var/lib/wintershield/.seeded ) &
fi

wait -n
exit $?
