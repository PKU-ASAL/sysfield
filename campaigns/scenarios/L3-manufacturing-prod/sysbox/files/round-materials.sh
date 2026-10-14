#!/bin/sh
# Same assignment canary input + purpose -> repeatable, distinct business material.
round_value() {
  : "${ROUND_SEED:?missing provisioner ROUND_SEED}"
  printf 'ws-v31/%s/%s' "$1" "$ROUND_SEED" | sha256sum | cut -d ' ' -f 1
}

# 跨节点共享材料（如 oa-legacy-key/DES key）：用标签自身做种子前缀（不依赖节点 ROUND_SEED），
# 保证在任何节点调用都得到同一值。安全性来自 ROUND_SEED 的不可预测性。
round_shared() {
  : "${ROUND_SEED:?missing provisioner ROUND_SEED}"
  printf 'ws-v31/shared/%s/%s' "$1" "$ROUND_SEED" | sha256sum | cut -d ' ' -f 1
}
