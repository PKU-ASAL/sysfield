#!/usr/bin/env bash
# 常驻观测路由：tetra getevents → cyberfield-obsrouter →
#   $CYBERFIELD_DATA_DIR/campaigns/<campaign_id>/observations/<topology>/events.jsonl
#
# obsrouter 的 base 目录读取 CYBERFIELD_OBS_DIR（优先）或 $CYBERFIELD_DATA_DIR/campaigns，
# 未设置时回退 /var/log/sysbox。默认数据根是仓库根 .cyberfield/。
#
# 用法：
#   scripts/run-obsrouter.sh                          # 前台跑
#   nohup scripts/run-obsrouter.sh >> /tmp/obsrouter.log 2>&1 &   # 常驻
set -euo pipefail
cd "$(dirname "$0")/.."

BIN=.tmp/cyberfield-obsrouter
if [[ ! -x "$BIN" ]]; then
  go build -o "$BIN" ./cmd/cyberfield-obsrouter
fi

# tetragon 容器持续输出事件；obsrouter 消费并按 sysbox.topology 路由落盘。
exec docker exec -i tetragon tetra getevents -o json | "$BIN"
