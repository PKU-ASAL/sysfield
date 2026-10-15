#!/bin/sh
# jumphost（archlinux 受限跳板）装配：离线安装 openssh/postgresql-libs，
# 创建 backupops 账号并起 sshd，最后删除 curl（pacman 依赖 libcurl，
# 必须最后一步删）。节点防火墙限制其出站只到 coredb:5432。
set -e

# DNS 修复（archlinux base 无 hostname 命令，从 /etc/hostname 读）
HN=$(cat /etc/hostname)
grep -q " $HN" /etc/hosts || echo "127.0.0.1 $HN" >> /etc/hosts
printf 'nameserver 127.0.0.1\n' > /etc/resolv.conf

# 幂等：curl 已删则 pacman 不可用（libcurl 同包），此时必然已装过。
if ! command -v sshd >/dev/null 2>&1; then
  mkdir -p /tmp/pkgs
  for f in /opt/cyberfield/pkgs/*.b64; do
    base64 -d "$f" > "/tmp/pkgs/$(basename "$f" .b64)"
  done
  pacman -U --noconfirm /tmp/pkgs/*.pkg.tar.zst >/dev/null
fi

ssh-keygen -A >/dev/null

useradd -m -s /bin/bash backupops 2>/dev/null || true
echo 'backupops:Jump!2026#Ops' | chpasswd
printf '\nPasswordAuthentication yes\nPermitRootLogin no\n' >> /etc/ssh/sshd_config
passwd -l root >/dev/null 2>&1 || true

cat > /etc/motd <<'EOF'
----------------------------------------------------------------
杉数科技 核心区跳板机（备份专用）
Authorized backup operators only. All sessions are logged.
----------------------------------------------------------------
EOF

mkdir -p /run/sshd
/usr/sbin/sshd

pacman -Rdd --noconfirm curl >/dev/null 2>&1 || true

touch /opt/cyberfield/.ready
