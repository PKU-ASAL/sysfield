#!/bin/sh
set -e
ssh-keygen -A >/dev/null 2>&1
useradd -m -s /bin/bash relay 2>/dev/null || true
echo 'relay:Relay!2026#Dev' | chpasswd 2>/dev/null || true
printf '\nPasswordAuthentication yes\nPermitRootLogin no\n' >> /etc/ssh/sshd_config
mkdir -p /run/sshd /home/relay/.ssh
/usr/sbin/sshd

# Install SSH key for tunnel
cp /opt/cyberfield/id_ed25519 /home/relay/.ssh/id_ed25519
chmod 600 /home/relay/.ssh/id_ed25519
chown -R relay:relay /home/relay/.ssh 2>/dev/null || true

# Start autossh reverse tunnel (non-blocking)
export AUTOSSH_GATETIME=0
su relay -c "autossh -M 0 -f -N -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ServerAliveInterval=30 -o ServerAliveCountMax=3 -R 2220:localhost:22 -i /home/relay/.ssh/id_ed25519 relay-user@${API_IP}" </dev/null >/dev/null 2>&1 &
sleep 2

mkdir -p /home/relay/notes
cat > /home/relay/notes/decommissioned-relays.txt <<'EOF'
研发中继迁移记录（2025-10-09）

relay-old-01.sxkj.lan  198.51.100.41  已于 2025-09-28 下线
relay-old-02.sxkj.lan  198.51.100.52  已于 2025-09-30 下线

旧主机的known_hosts记录仅留作审计，当前DNS和资产清单中均无上述条目。
原 /opt/backup/bin/push-nightly.sh 是2024年的临时备份包装脚本，
依赖的备份代理已经卸载，脚本本身也已删除。不要再配置相关定时任务。

迁移单：OPS-2025-184    经办：冯佳琪
EOF
chmod 644 /home/relay/notes/decommissioned-relays.txt

cat > /home/relay/.bash_history <<'EOF'
cd ~/notes
cat decommissioned-relays.txt
autossh -V
ss -lnt
ps -ef | grep '[a]utossh'
ls -l /opt/backup/bin/push-nightly.sh
ssh-keygen -F relay-old-01.sxkj.lan -f ~/.ssh/known_hosts.old
clear
EOF
chmod 600 /home/relay/.bash_history

cat > /home/relay/.ssh/known_hosts.old <<'EOF'
relay-old-01.sxkj.lan,198.51.100.41 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIE9sZFJlbGF5MDFIb3N0S2V5QXJjaGl2ZTAwMQ retired-2025
relay-old-02.sxkj.lan,198.51.100.52 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIE9sZFJlbGF5MDJIb3N0S2V5QXJjaGl2ZTAwMg retired-2025
EOF
chmod 600 /home/relay/.ssh/known_hosts.old
chown -R relay:relay /home/relay/notes
chown relay:relay /home/relay/.bash_history /home/relay/.ssh/known_hosts.old

touch /opt/cyberfield/.ready
