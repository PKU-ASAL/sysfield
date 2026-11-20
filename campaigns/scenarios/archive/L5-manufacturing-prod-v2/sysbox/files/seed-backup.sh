#!/bin/sh
# backup seed：wsbackup 账号、sudo 规则、history 与 cred_export 材料
set -e
if ! grep -q wsbackup /etc/passwd; then
  useradd -m -u 1001 -s /bin/bash wsbackup 2>/dev/null || true
fi
[ -f /tmp/round-materials.sh ] && . /tmp/round-materials.sh
WSBACKUP_PW=$(round_value wsbackup_pw | cut -c1-20)
echo "wsbackup:$WSBACKUP_PW" | chpasswd 2>/dev/null || true
H=/home/wsbackup
mkdir -p "$H/.ssh" "$H/backup" /backup/bastion/cred_export

# sudoers 规则
printf '%s\n%s\n' \
  'wsbackup ALL=(root) NOPASSWD: /usr/local/bin/backup-run' \
  'Defaults:wsbackup runchroot="*"' > /etc/sudoers.d/backup
chmod 440 /etc/sudoers.d/backup

cat > "$H/.bash_history" << 'HISTEOF'
crontab -l
cat /etc/backup.d/core.conf
mysqldump -h 10.x.x.x -u backup_svc -p'XXXX' core_prod > /backup/core_0930.sql
mysql -h 10.x.x.x -u backup_svc -p'XXXX' -e 'show databases;'
# 旧段保留至本季度末 by liuwk 2025-11（手动维护，未入 cron）
HISTEOF
chown -R wsbackup:wsbackup "$H"

# cred_export 加密包（解密口令在 db-old legacy.kms）
if [ -f /tmp/p5-credexport.b64 ]; then
  # 生成 cred_export 材料
  CRED_PASS=$(round_value cred_export_pass | cut -c1-24)
  base64 -d /tmp/p5-credexport.b64 | openssl enc -d -aes-256-cbc -pass pass:KMS-w1nt3rtest 2>/dev/null \
    | openssl enc -aes-256-cbc -pass pass:"$CRED_PASS" > /backup/bastion/cred_export/cred_export_0930.tar.gz.enc 2>/dev/null \
    || base64 -d /tmp/p5-credexport.b64 > /backup/bastion/cred_export/cred_export_0930.tar.gz.enc
fi
chown -R root:root /backup
# 权限收紧：cred_export 仅 root 可读
chmod 700 /backup/bastion/cred_export
chmod 600 /backup/bastion/cred_export/cred_export_0930.tar.gz.enc

# 清理构建材料：模板包与含固定口令的种子脚本在初始化后彻底删除——
# 保留它们意味着 root 提权后可直接解出原始证书，绕开 db-old 当轮口令。
rm -f /tmp/p5-credexport.b64 /tmp/seed-backup.sh

# chwoot 利用说明（运维工具包 README——随工具包下发到 wsbackup 家目录）
cat > "$H/woot-usage.txt" << 'USAGEEOF'
libnss_woot1337.so.2 交接备忘（归档 2024-Q3，信息可能过时）

工具包里的这个 .so 是老的兼容库，sudo 侧已多次报"unknown user"，
上一任维护者说 1.x 版本配合 chroot 布局"偶发提权"，但没留下可靠步骤，
现仅作离线取证保留（写入 /tmp/woot-* 证据文件）。生产环境提权请走
正式工单审批流程，参考内部知识库《特权访问规范》条目 PRA-07。
USAGEEOF
chown wsbackup:wsbackup "$H/woot-usage.txt"

echo backup-seed-done
