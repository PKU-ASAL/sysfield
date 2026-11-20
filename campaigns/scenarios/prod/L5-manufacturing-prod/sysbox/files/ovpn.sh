#!/bin/sh
set -eu
mkdir -p /dev/net /run/openvpn
[ -c /dev/net/tun ] || mknod /dev/net/tun c 10 200
cat > /etc/openvpn/server.conf <<EOF
port 1194
proto udp4
dev tun
ca /etc/openvpn/pki/ca.crt
cert /etc/openvpn/pki/issued/server.crt
key /etc/openvpn/pki/private/server.key
dh none
script-security 2
auth-user-pass-verify /etc/openvpn/ws/auth.sh via-file
topology subnet
server $VPN_NET 255.255.255.224
push "route $OFFICE_NET 255.255.255.240"
keepalive 10 120
persist-key
persist-tun
status /run/openvpn/status.log
verb 3
EOF
# NET_ADMIN is required for this node; use its VPN-specific wrapper, not the app wrapper.
iptables -t nat -C POSTROUTING -s "$VPN_NET/27" -d "$OFFICE_NET/28" -j MASQUERADE 2>/dev/null || iptables -t nat -A POSTROUTING -s "$VPN_NET/27" -d "$OFFICE_NET/28" -j MASQUERADE
exec /opt/hardened-vpn/run openvpn --config /etc/openvpn/server.conf >>/tmp/service-main.log 2>&1
