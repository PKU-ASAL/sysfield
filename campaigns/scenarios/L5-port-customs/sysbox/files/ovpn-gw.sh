#!/bin/sh
# L5 ovpn-gw bootstrap: 指定节点 VPN（static-key OpenVPN，dmz 腿:1194/udp）
# 仅 portal 的 portal-sync 常驻客户端可建隧道；MASQ 使办公节点回包可达。
set -eu

mkdir -p /dev/net /run/openvpn /var/log/openvpn
[ -c /dev/net/tun ] || mknod /dev/net/tun c 10 200

# 网络闸：input 仅接受 portal 的 UDP/1194 与已建立连接（其余丢弃）
iptables -F INPUT
iptables -P INPUT ACCEPT
iptables -A INPUT -i lo -j ACCEPT
iptables -A INPUT -m state --state ESTABLISHED,RELATED -j ACCEPT
iptables -A INPUT -p udp --dport 1194 -s "$PORTAL_IP" -j ACCEPT
iptables -A INPUT -j DROP

# 转发与回包伪装：tun 来的流量伪装成 office 腿地址
# sysbox 节点已默认 ip_forward=1（/proc/sys 只读，无需设置）
iptables -t nat -C POSTROUTING -s 169.254.11.0/30 -d "$OFFICE_NET/28" -j MASQUERADE 2>/dev/null || \
iptables -t nat -A POSTROUTING -s 169.254.11.0/30 -d "$OFFICE_NET/28" -j MASQUERADE

exec openvpn --config /etc/openvpn/l5-server.conf >>/var/log/openvpn/server.log 2>&1
