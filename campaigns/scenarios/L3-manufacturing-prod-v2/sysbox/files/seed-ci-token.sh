#!/bin/sh
# CI 只读 Gogs 令牌落盘脚本：令牌由轮次材料派生，仅在运行时注入，不落业务文件。
set -eu
: "${ROUND_SEED:?seed-ci-token: 缺失 ROUND_SEED}"
printf '%s' "$(printf 'ws-v31/gogs_ci_token/%s' "$ROUND_SEED" | sha256sum | cut -c1-20)" > /opt/ws-init/gogs.token
chmod 644 /opt/ws-init/gogs.token
