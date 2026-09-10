#!/bin/sh
# L3 redis 节点的 flaglization：种通往 mysql 的线索（静态凭证）。
#
# redis 未授权访问是攻击链第 2 跳：参赛者经 web RCE 后横向到这里，GET 此 key
# 拿到 mysql 连接凭证。静态值，不走 secret 通道。
set -e

# 等 redis-server 就绪（镜像是异步启动的）
for i in $(seq 1 60); do
  redis-cli PING >/dev/null 2>&1 && break
  sleep 2
done

redis-cli SET db:credential 'shop_user:shop_pass'

# 藏 redis-flag（攻击链第 2 跳）：未授权后 GET flag key 拿分。
redis-cli SET flag "$REDIS_FLAG"
