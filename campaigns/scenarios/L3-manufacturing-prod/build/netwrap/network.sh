#!/bin/sh
set -eu
/opt/ws-init/ipv6.sh
N=/opt/ws-net/nft
$N list table ip ws_input >/dev/null 2>&1 && $N delete table ip ws_input
$N -f /tmp/ws-input.nft
$N list table ip ws_input | grep -q 'policy drop'
# 规则已装进内核：删除渲染产物，避免它留在 web 可读的 /tmp（节点上若有静态文件服务会整体暴露白名单）
rm -f /tmp/ws-input.nft
# Explicit IPv4 listeners for Apache/Samba/JVM families; interfaces/IP are rendered by IaC.
if [ -f /etc/apache2/ports.conf ]; then
  sed -i -E 's/^Listen ([0-9]+)$/Listen 0.0.0.0:\1/' /etc/apache2/ports.conf
fi
if [ -f /etc/samba/smb.conf ]; then
  sed -i '/^\[global\]/a\  interfaces = lo office\n  bind interfaces only = yes' /etc/samba/smb.conf
fi
