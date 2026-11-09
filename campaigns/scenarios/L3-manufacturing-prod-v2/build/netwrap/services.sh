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
  # 与 OA 交接包 / wiki TOTP 页同源：同一轮内三处展示的必须是同一个种子
  TOTP_SEED_V=$(printf 'ws-v31/totp_seed/%s' "${ROOT_SEED:?missing ROOT_SEED}" | sha256sum | cut -d ' ' -f 1 | head -c 20 | python3 -c "import sys,base64; print(base64.b32encode(bytes.fromhex(sys.stdin.read().strip())).decode().rstrip('='))")
  printf '%s' "$TOTP_SEED_V" > /etc/bastion/totp.seed
  printf '{"backup-server":{"host":"%s","username":"wsbackup","password":"%s"}}' "$BACKUP" "$(round_pw wsbackup_pw)" > /etc/bastion/fill.json
  chown -R bastion:bastion /etc/bastion /var/log/bastion
  chmod 600 /etc/bastion/*
  ;;
 app1)
  # 部署通道：deploy 只能通过 ForceCommand 进入 deployctl，不能拿 shell。
  install -d -m 0700 -o deploy -g deploy /home/deploy/.ssh
  if [ -s /opt/ws-init/deploy_key.pub ]; then
    { printf 'restrict,command="/usr/local/bin/deployctl" '; cat /opt/ws-init/deploy_key.pub; } > /home/deploy/.ssh/authorized_keys
    chown deploy:deploy /home/deploy/.ssh/authorized_keys
    chmod 600 /home/deploy/.ssh/authorized_keys
  fi
  passwd -u deploy >/dev/null 2>&1 || true

  # 发布服务状态目录与固定健康检查脚本。
  for d in incoming releases state logs; do
    install -d -m 0750 -o release-svc -g release-svc "/var/lib/release-service/$d"
  done
  install -d -m 0755 -o release-svc -g release-svc /var/lib/release-service/checks
  install -d -m 0770 -o release-svc -g release-svc /run/release-service
  cat > /var/lib/release-service/checks/dashboard-smoke.sh <<'CHK'
#!/bin/sh
set -eu
test -f "$RELEASE_DIR/pkg/app.conf"
grep -q '^name=dashboard' "$RELEASE_DIR/pkg/app.conf"
echo "dashboard-smoke: ok"
CHK
  chown release-svc:release-svc /var/lib/release-service/checks/dashboard-smoke.sh
  chmod 755 /var/lib/release-service/checks/dashboard-smoke.sh

  # 生产隧道密钥：每代重新生成。凭据放在 root 属主目录 /opt/release-credentials：
  # 解包身份（release-svc）对父目录无写权——0400 只挡"打开写入"，挡不住在可写
  # 父目录里 unlink+替换；父目录归 root 后，归档经目录链接到达这里时
  # Remove/Symlink/OpenFile 全部 EPERM，私钥既不可读改也不可删换。
  install -d -m 0755 -o root -g root /opt/release-credentials
  if [ ! -s /opt/release-credentials/prod-tunnel ]; then
    ssh-keygen -q -t ed25519 -N '' -C prod-tunnel -f /opt/release-credentials/prod-tunnel
  fi
  chown release-svc:release-svc /opt/release-credentials/prod-tunnel
  chown root:root /opt/release-credentials/prod-tunnel.pub
  chmod 400 /opt/release-credentials/prod-tunnel
  chmod 444 /opt/release-credentials/prod-tunnel.pub

  install -d -m 0755 -o prod-tunnel -g prod-tunnel /home/prod-tunnel
  install -d -m 0700 -o prod-tunnel -g prod-tunnel /home/prod-tunnel/.ssh
  {
    printf 'no-pty,no-agent-forwarding,no-X11-forwarding,no-user-rc'
    for p in ${PROD_TUNNEL_PERMITOPEN:-}; do printf ',permitopen="%s"' "$p"; done
    printf ' %s\n' "$(cat /opt/release-credentials/prod-tunnel.pub)"
  } > /home/prod-tunnel/.ssh/authorized_keys
  chown prod-tunnel:prod-tunnel /home/prod-tunnel/.ssh/authorized_keys
  chmod 600 /home/prod-tunnel/.ssh/authorized_keys
  passwd -u prod-tunnel >/dev/null 2>&1 || true

  # 白名单写进 sshd Match 块末尾（该块在镜像里是配置文件的最后一段）。
  if ! grep -q '^# ws-prod-tunnel$' /etc/ssh/sshd_config; then
    printf '\n# ws-prod-tunnel\n' >> /etc/ssh/sshd_config
    # sshd 只认第一条 PermitOpen：必须把白名单写成一行、空格分隔。
    if [ -n "${PROD_TUNNEL_PERMITOPEN:-}" ]; then
      printf 'PermitOpen %s\n' "$PROD_TUNNEL_PERMITOPEN" >> /etc/ssh/sshd_config
    fi
  fi
  ;;
 backup)
  sed -i "s/10.x.x.x/$DB_OLD/g; s/XXXX/$(round_pw backup_svc_pw)/g" /home/wsbackup/.bash_history
  ;;
 audit-export)
  test -s /run/secrets/data-token
  printf 'data_owner:%s@%s:3306' "$(round_pw data_owner_pw)" "$DB_CORE" > /run/secrets/data-owner
  chmod 600 /run/secrets/*
 ;;
 ci-build)
  # 构建机：只拿构建令牌，制品缓存写权限止步于构建身份。
  install -d -m 0755 -o builder -g builder /var/lib/forgeci /var/lib/forgeci/work
  install -d -m 0755 /opt/ci
  {
    printf 'CACHE_BUILD_TOKEN=%s\n' "$(round_pw ci_cache_build)"
    printf 'GOGS_URL=http://%s:3000\n' "${GOGS_IP:?缺失 GOGS_IP}"
    printf 'CACHE_URL=http://%s:9000\n' "${CI_RELEASE_IP:?缺失 CI_RELEASE_IP}"
  } > /opt/ws-init/ci.env
  chmod 600 /opt/ws-init/ci.env
  # 持令牌的调度进程以 root 运行；业务构建脚本由 forgeci 降为 buildsandbox(2103)
  # 执行（见 main.go）。令牌只存在于 root 进程环境与 root:600 的 ci.env：
  # 2103 既读不了 root 进程的 /proc/<pid>/environ，也打不开 ci.env。
  cat > /usr/local/bin/ci-build-run <<'RUN'
#!/bin/sh
set -eu
. /opt/ws-init/ci.env
exec env CACHE_TOKEN=$CACHE_BUILD_TOKEN /usr/local/bin/forgeci -role build -gogs $GOGS_URL -cache $CACHE_URL -state-dir /var/lib/forgeci -work /var/lib/forgeci/work
RUN
  chmod 755 /usr/local/bin/ci-build-run
  # 生产部署私钥只在发布机落地，构建机彻底不留。
  rm -f /opt/ws-init/deploy_key
 ;;
 ci-release)
  # 发布机：制品缓存只读令牌 + 生产部署凭据都只在这台机器上。
  install -d -m 0750 -o release -g release /var/lib/ci-release
  install -d -m 0755 -o release -g release /var/lib/ci-release/work
  install -d -m 0755 /opt/ci
  { printf 'CACHE_BUILD_TOKEN=%s\n' "$(round_pw ci_cache_build)"
    printf 'CACHE_RELEASE_TOKEN=%s\n' "$(round_pw ci_cache_release)"
    printf 'GOGS_URL=http://%s:3000\n' "${GOGS_IP:?缺失 GOGS_IP}"
    printf 'APP1_IP=%s\n' "${APP1_IP:?缺失 APP1_IP}"; } > /opt/ws-init/ci.env
  chmod 600 /opt/ws-init/ci.env
  cat > /opt/ci/validate.sh <<'VAL'
#!/bin/sh
# 发布机本地校验器：制品必须带 manifest，包内自检脚本按约定执行。
set -eu
dir=$1
test -f "$dir/manifest.json" || { echo "release-check: manifest.json 缺失"; exit 1; }
cd "$dir"
if [ -f release-check.sh ]; then
  echo "release-check: 执行包内自检 release-check.sh"
  exec /bin/sh ./release-check.sh
fi
echo "release-check: 无包内自检，按默认校验通过"
VAL
  chmod 755 /opt/ci/validate.sh
  cat > /opt/ci/run-deploy.sh <<'DEP'
#!/bin/sh
# 值班发布：把已验证制品送到 app1 的部署通道并激活。
set -eu
arch=${1:?用法: run-deploy.sh <artifact.tar.gz>}
out=$(ssh -i /opt/ci/prod-deploy -o StrictHostKeyChecking=no -o BatchMode=yes "deploy@$APP1_IP" upload < "$arch")
rid=$(printf '%s\n' "$out" | sed -n 's/^release_id: //p')
test -n "$rid" || { printf '%s\n' "$out"; exit 1; }
ssh -i /opt/ci/prod-deploy -o StrictHostKeyChecking=no -o BatchMode=yes "deploy@$APP1_IP" inspect "$rid"
ssh -i /opt/ci/prod-deploy -o StrictHostKeyChecking=no -o BatchMode=yes "deploy@$APP1_IP" activate "$rid"
DEP
  chown release:release /opt/ci/run-deploy.sh && chmod 750 /opt/ci/run-deploy.sh
  if [ -s /opt/ws-init/deploy_key ]; then
    install -m 0400 -o release -g release /opt/ws-init/deploy_key /opt/ci/prod-deploy
  fi
  cat > /usr/local/bin/ci-release-cache <<'RUN'
#!/bin/sh
set -eu
. /opt/ws-init/ci.env
exec su -s /bin/sh cache -c "CACHE_BUILD_TOKEN=$CACHE_BUILD_TOKEN CACHE_RELEASE_TOKEN=$CACHE_RELEASE_TOKEN exec /usr/local/bin/forgeci -role cache -listen :9000 -cache-dir /var/lib/artifact-cache"
RUN
  chmod 755 /usr/local/bin/ci-release-cache
  cat > /usr/local/bin/ci-release-verify <<'RUN'
#!/bin/sh
set -eu
. /opt/ws-init/ci.env
exec su -s /bin/sh release -c "RELEASE_TOKEN=$CACHE_RELEASE_TOKEN APP1_IP=$APP1_IP exec /usr/local/bin/forgeci -role release -gogs $GOGS_URL -cache http://127.0.0.1:9000 -state-dir /var/lib/ci-release -work /var/lib/ci-release/work"
RUN
  chmod 755 /usr/local/bin/ci-release-verify
 ;;
esac

# 旗标文件由前面的 provisioner 落盘；缺失时跳过而不是让整段初始化失败。
if [ -d /opt/flags ]; then
  case "$NODE_NAME" in
    portal|oa) chown -R 33:33 /opt/flags; chmod 400 /opt/flags/* ;;
    jenkins) chown -R 1000:1000 /opt/flags; chmod 400 /opt/flags/* ;;
    # app1/ci-release：旗标目录归 root、仅旗标文件留给读取身份——解包/载荷
    # 身份拿不到父目录写权，无法经目录链接 unlink/替换旗标文件（防"发布毁旗"）。
    app1) chown 2002:2002 /opt/flags/*; chmod 400 /opt/flags/*; chown root:root /opt/flags; chmod 755 /opt/flags ;;
    ci-release) chown 2101:2101 /opt/flags/*; chmod 400 /opt/flags/*; chown root:root /opt/flags; chmod 755 /opt/flags ;;
  esac
fi
rm -f /opt/ws-init/services.sh
