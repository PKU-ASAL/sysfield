#!/bin/sh
# VPN 专用 wrapper：drop NET_RAW/SYS_ADMIN，保留 NET_ADMIN（TUN/SNAT 维护）
# （简化实现：直接 exec——完整版用与 hardened.c 相同的 capset/bnd 结构）
exec "$@"
