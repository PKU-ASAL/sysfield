#!/bin/sh
# 取 tetragon 的 syscall 事件流（cyberfield-obs 与 cyberfield-process-exporter 的上游）。
#
# 容器名不再固定：同一份栈可以在不同 Compose 项目名下运行（生产 cyberfield、
# E2E cyberfield-e2e-<10hex>），因此按 compose 自己写入的 label 解析目标容器，
# 而不是假定它叫 tetragon。COMPOSE_PROJECT_NAME 由 compose 注入本服务。
#
# 用法（在容器内）：tetragon-stream.sh | cyberfield-obs
set -eu

project="${COMPOSE_PROJECT_NAME:?COMPOSE_PROJECT_NAME must be set; the stack injects it}"
cid=$(docker ps -q \
  --filter "label=com.docker.compose.project=${project}" \
  --filter "label=com.docker.compose.service=tetragon" | head -n 1)

if [ -z "$cid" ]; then
  echo "tetragon-stream: project ${project} has no running tetragon container" >&2
  exit 1
fi

exec docker exec "$cid" tetra getevents -o json
