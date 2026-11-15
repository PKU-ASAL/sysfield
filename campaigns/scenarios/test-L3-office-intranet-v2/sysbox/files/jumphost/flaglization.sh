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
JUMPHOST_PASSWORD=$(printf 'jumphost:%s' "$JENKINS_FLAG" | sha256sum | cut -d' ' -f1)
echo "backupops:$JUMPHOST_PASSWORD" | chpasswd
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

mkdir -p /home/backupops/ops-archive /home/backupops/.ssh
cat > /home/backupops/ops-archive/retired-jumphosts.txt <<'EOF'
核心跳板机更换核对单（2025-08-16）

jump-old-01.sxkj.lan   203.0.113.18  已关机并注销
jump-old-02.sxkj.lan   203.0.113.27  已关机并注销

两台旧机的本地账号均已停用，旧主机密钥只保留在审计归档中。
2024版恢复流程提到的 /usr/local/sbin/nightly-backup-2024.sh 已废弃，
本机不存在该脚本，旧 cron 项也已移除。恢复演练以当前变更单为准。

核对：郑凯文    批准：吴国强
EOF
chmod 644 /home/backupops/ops-archive/retired-jumphosts.txt

cat > /home/backupops/.bash_history <<'EOF'
cat ~/ops-archive/retired-jumphosts.txt
psql --version
ls -l /usr/local/sbin/nightly-backup-2024.sh
ss -lnt
ssh-keygen -F jump-old-01.sxkj.lan -f ~/.ssh/known_hosts.old
df -h
clear
EOF
chmod 600 /home/backupops/.bash_history

cat > /home/backupops/.ssh/known_hosts.old <<'EOF'
jump-old-01.sxkj.lan,203.0.113.18 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIE9sZEp1bXAwMUhvc3RLZXlBcmNoaXZlMDAx retired-2025
jump-old-02.sxkj.lan,203.0.113.27 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIE9sZEp1bXAwMkhvc3RLZXlBcmNoaXZlMDAy retired-2025
EOF
chmod 700 /home/backupops/.ssh
chmod 600 /home/backupops/.ssh/known_hosts.old
chown -R backupops:backupops /home/backupops/ops-archive /home/backupops/.ssh
chown backupops:backupops /home/backupops/.bash_history

pacman -Rdd --noconfirm curl >/dev/null 2>&1 || true

touch /opt/cyberfield/.ready
