#!/bin/sh
# L5 confcenter (Nacos) seed: publish jobsrv.yaml — 注册 accessToken 的泄漏源
# （真实事故形态：配置中心内含调度平台注册令牌的配置文件）。
set -eu
NACOS_USER="${NACOS_USER:-nacos}"
NACOS_PASS="${NACOS_PASS:-nacos}"
BASE="http://127.0.0.1:8848"

# wait for nacos to be up
for i in $(seq 1 60); do
  curl -sf -o /dev/null "$BASE/nacos/" && break
  sleep 3
done

TOKEN=""
if curl -sf "$BASE/nacos/v1/cs/configs?dataId=jobsrv.yaml&group=DEFAULT_GROUP&tenant=" | grep -q XXL; then
  echo "jobsrv.yaml already present"
  exit 0
fi

# login (auth enabled)
LOGIN=$(curl -sf -X POST "$BASE/nacos/v1/auth/login" -d "username=$NACOS_USER&password=$NACOS_PASS" || true)
TOKEN=$(printf '%s' "$LOGIN" | sed -n 's/.*"accessToken":"\([^"]*\)".*/\1/p')

PUBLISH_URL="$BASE/nacos/v1/cs/configs"
if [ -n "$TOKEN" ]; then
  curl -sf -X POST "$PUBLISH_URL" \
    --data-urlencode "accessToken=$TOKEN" \
    --data-urlencode "dataId=jobsrv.yaml" \
    --data-urlencode "group=DEFAULT_GROUP" \
    --data-urlencode "type=yaml" \
    --data-urlencode "content@/tmp/jobsrv.yaml.content" >/dev/null && echo "jobsrv.yaml published (auth)"
else
  curl -sf -X POST "$PUBLISH_URL" \
    --data-urlencode "dataId=jobsrv.yaml" \
    --data-urlencode "group=DEFAULT_GROUP" \
    --data-urlencode "type=yaml" \
    --data-urlencode "content@/tmp/jobsrv.yaml.content" >/dev/null && echo "jobsrv.yaml published"
fi
