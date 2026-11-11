#!/bin/sh
# L5 portal VPN client config writer (exec provisioner on the portal node).
# portal-sync.service 常驻客户端：开机即连，tun0 常在（entrypoint 已带起 openvpn daemon）。
set -eu
mkdir -p /etc/openvpn /dev/net
[ -c /dev/net/tun ] || mknod /dev/net/tun c 10 200 || true

cat > /etc/openvpn/l5-client.conf <<EOF
dev tun
proto udp
remote $OVPN_SERVER_IP 1194
resolv-retry infinite
nobind
persist-key
persist-tun
secret /etc/openvpn/l5-static.key
cipher AES-256-CBC
ifconfig 169.254.11.2 169.254.11.1
route $OFFICE_NET 255.255.255.240
verb 1
EOF

# v1 遗留检查脚本（真实感：运维留下的连通性自检）
cat > /usr/local/bin/office-check.sh <<'EOF'
#!/bin/sh
# office connectivity via portal-sync tun0
for h in oa iam fileshare wiki mail; do
  ping -c1 -W1 $h >/dev/null 2>&1 && echo "$h ok" || echo "$h fail"
done
EOF
chmod +x /usr/local/bin/office-check.sh
echo "portal-sync client config written (server=$OVPN_SERVER_IP office=$OFFICE_NET/28)"
