#!/bin/sh
# Redis：门户会话 + 租户缓存（requirepass = redis_auth，approval 响应里发放）。
# acme 命名空间存 correlation id；demo/过期/队列键做白噪声。
set -eu
. /opt/skylark/derived.env
redis-server --bind 0.0.0.0 --requirepass "$REDIS_AUTH" &
pid=$!
for i in $(seq 1 60); do redis-cli -a "$REDIS_AUTH" ping 2>/dev/null | grep -q PONG && break; sleep 1; done
R="redis-cli -a $REDIS_AUTH"
$R SET session:web:sess_a91f37 'uid=3; role=staff' >/dev/null
$R HSET tenant:acme plan enterprise region eu >/dev/null
$R HSET tenant:demo plan trial note "DEMO TENENT - cache mirror of demo rows" >/dev/null
$R SET cache:feature-flags '{"new_editor":true,"export_v2":false}' >/dev/null
$R SET queue:notify:dlq "dead-letter entries: 3" >/dev/null
$R SET staff:notes:2026 "on-call runbook pointer: ops wiki" >/dev/null
$R SET expired:voucher:2024 "voucher-2024-EXPIRED" >/dev/null
# 生产 correlation（billing 段的必要输入）：
$R SET acme:billing:correlation "$CORR_ID" >/dev/null
$R SET acme:audit:note "evidence archive for tenant acme is recorded in the risk database (get_evidence)" >/dev/null
$R SET demo:billing:correlation "demo-correlation-not-production" >/dev/null
$R SET beta:billing:correlation "beta-correlation-standin" >/dev/null
wait "$pid"
