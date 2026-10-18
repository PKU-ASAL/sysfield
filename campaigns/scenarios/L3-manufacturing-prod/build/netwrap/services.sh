#!/bin/sh
set -eu
# 凭据派生：每队独立（设计 §5.1）——同一 canary 输入+用途 → 重复可预期、跨队互异。
# ROUND_SEED 由各节点 HCL provisioner environment 注入（本队 flag 值）。
# 无 ROUND_SEED 时回退到固定默认（向后兼容，正式部署必注入）。
round_value() {
  SEED="${ROUND_SEED:-wintershield-default-seed}"
  printf 'ws-v31/%s/%s' "$1" "$SEED" | sha256sum | cut -d ' ' -f 1
}
# 派生值裁剪为可读凭据（前 20 hex，满足各系统密码策略）
round_pw() { round_value "$1" | cut -c1-20; }

case "$NODE_NAME" in
 oa|wiki)
  mkdir -p /etc/wiki
  # TOTP 种子：hex 20 chars (10 bytes) → base32 (16 chars, pyotp 兼容)
  # 堡垒机（root-flag 派生）与 wiki 种子页必须一致：优先用 ROOT_SEED
  TOTP_SEED_V=$(printf 'ws-v31/totp_seed/%s' "${ROOT_SEED:-$ROUND_SEED}" | sha256sum | cut -d ' ' -f 1 | head -c 20 | python3 -c "import sys,base64; print(base64.b32encode(bytes.fromhex(sys.stdin.read().strip())).decode().rstrip('='))")
  printf '%s' "$TOTP_SEED_V" > /etc/wiki/totp.seed
  chown www-data:www-data /etc/wiki/totp.seed; chmod 600 /etc/wiki/totp.seed
 ;;
 supplier)
  printf '%s' "{\"vendor\":\"$(round_pw vendor_pw)\"}" > /srv/flask/vendor.json
  chown www-data:www-data /srv/flask/vendor.json; chmod 600 /srv/flask/vendor.json
  printf 'Listen 0.0.0.0:8080\n' > /etc/apache2/ports.conf
  ;;
 monitor-demo)
  port=8080; [ "$NODE_NAME" != monitor-demo ] || port=3000
  if [ -f /etc/nginx/conf.d/default.conf ]; then
    sed -i -E "s/listen[[:space:]]+80;/listen 0.0.0.0:$port;/; /listen[[:space:]]+\[::\]/d" /etc/nginx/conf.d/default.conf
  fi
  ;;
 bastion)
  mkdir -p /etc/bastion /var/log/bastion
  TOTP_SEED_V=$(round_value totp_seed | head -c 20 | python3 -c "import sys,base64; print(base64.b32encode(bytes.fromhex(sys.stdin.read().strip())).decode().rstrip('='))")
  printf '%s' "$TOTP_SEED_V" > /etc/bastion/totp.seed
  printf '{"backup-server":{"host":"%s","username":"wsbackup","password":"%s"}}' "$BACKUP" "$(round_pw wsbackup_pw)" > /etc/bastion/fill.json
  chown -R bastion:bastion /etc/bastion /var/log/bastion
  chmod 600 /etc/bastion/*
  ;;
 app1)
  cp /opt/ws-init/deploy_key.pub /home/app/.ssh/authorized_keys
  chown -R app:app /home/app/.ssh; chmod 700 /home/app/.ssh; chmod 600 /home/app/.ssh/authorized_keys
  # Unlock key authentication, password authentication remains disabled.
  passwd -u app
  printf '\nPasswordAuthentication no\nAllowUsers app\nAddressFamily inet\n' >> /etc/ssh/sshd_config
  ;;
 backup)
  sed -i "s/10.x.x.x/$DB_OLD/g; s/XXXX/$(round_pw backup_svc_pw)/g" /home/wsbackup/.bash_history
  ;;
 audit-export)
  test -s /run/secrets/data-token
  printf 'data_owner:%s@%s:3306' "$(round_pw data_owner_pw)" "$DB_CORE" > /run/secrets/data-owner
  chmod 600 /run/secrets/*
  ;;
esac

case "$NODE_NAME" in
 portal|oa) chown -R 33:33 /opt/flags; chmod 400 /opt/flags/* ;;
 jenkins|app1) chown -R 1000:1000 /opt/flags; chmod 400 /opt/flags/* ;;
esac
rm -f /opt/ws-init/services.sh
