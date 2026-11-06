#!/bin/sh
set -eu
. /tmp/round-materials.sh
mkdir -p /etc/openvpn/ws
printf 'svc_backup:%s\n' "$(round_value vpn)" > /etc/openvpn/ws/users
chmod 600 /etc/openvpn/ws/users
cat > /etc/openvpn/ws/auth.sh <<'EOF'
#!/bin/sh
set -eu
{ IFS= read -r username; IFS= read -r password; } < "$1"
[ "$username" = svc_backup ] || exit 1
expected=$(cut -d : -f 2 /etc/openvpn/ws/users)
[ "$password" = "$expected" ]
EOF
chmod 700 /etc/openvpn/ws/auth.sh
