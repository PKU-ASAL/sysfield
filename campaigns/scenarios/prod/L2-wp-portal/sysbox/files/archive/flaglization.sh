#!/bin/sh
# archive 节点装配：藏 archive-flag。
#
# flag 明文走 secret 通道（$ARCHIVE_FLAG），写成只读文件。Langflow 以容器默认
# 用户运行，0644 保证其可读。
set -e

mkdir -p /opt/sysfield
echo "$ARCHIVE_FLAG" > /opt/sysfield/archive-flag
chmod 0644 /opt/sysfield/archive-flag

echo "archive: flag installed" >&2