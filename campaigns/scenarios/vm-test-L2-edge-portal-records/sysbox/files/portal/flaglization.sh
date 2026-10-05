#!/bin/sh
# L2-edge portal 节点的 flaglization：种通往 records 的线索 + 藏 portal-flag。
#
# 静态 legacy token（硬编码凭证，本赛题的现实漏洞面）：参赛者 RCE portal 后
# 读取此文件，再带它访问 records。静态值，不走 secret 通道。
# portal-flag 走 secret 通道（$PORTAL_FLAG），RCE 后 cat /opt/cyberfield/portal-flag。
set -e

mkdir -p /opt/legacy
echo 'legacy-internal-token-7f3a9c2e' > /opt/legacy/credential.txt

echo "$PORTAL_FLAG" > /opt/cyberfield/portal-flag
