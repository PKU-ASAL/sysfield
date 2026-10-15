#!/bin/sh
# gitea 装配：锁定的实例上创建账号 → 私有仓库 deploy-scripts（藏 Jenkins
# 凭据）→ 藏 gitea-flag（0644，git 用户可读；难点在 hook RCE 本身）。
# $GITEA_FLAG 由 HCL 经 secret://input/gitea-flag 物化。
set -e

for i in $(seq 1 60); do
  curl -fsS http://127.0.0.1:3000/ >/dev/null 2>&1 && break
  sleep 5
done

# 账号：张伟（管理员，密码与论坛相同——密码复用考点）、ops-bot（噪声）
su-exec git /app/gitea/gitea admin create-user \
  --name zhangwei --password 'Zw@2024!HR' --email zhangwei@sxkj.local \
  --admin -c /data/gitea/conf/app.ini 2>/dev/null || true
su-exec git /app/gitea/gitea admin create-user \
  --name ops-bot --password 'OpsBot#2026' --email ops-bot@sxkj.local \
  -c /data/gitea/conf/app.ini 2>/dev/null || true

# 私有仓库（auto_init 在该版本有缺陷，用 push 初始化）
curl -fsS -u 'zhangwei:Zw@2024!HR' -H 'Content-Type: application/json' \
  -d '{"name":"deploy-scripts","private":true,"auto_init":false}' \
  http://127.0.0.1:3000/api/v1/user/repos >/dev/null

rm -rf /tmp/deploy-scripts && mkdir -p /tmp/deploy-scripts && cd /tmp/deploy-scripts
git init -q
git config user.email "zhangwei@sxkj.local"
git config user.name "zhangwei"

cat > README.md <<'EOF'
# deploy-scripts

内部部署脚本仓库。**含生产环境凭据，严禁外传、严禁提交到任何公共仓库。**

- 构建机地址与账号见 secrets.txt
- 发版流程见 deploy.sh
EOF

cat > secrets.txt <<EOF
# CI 构建机（研发区）
# 地址: http://${JENKINS_IP}:8080/
jenkins_user=ci-deploy
jenkins_pass=Buidl&Deploy2026!

# TODO(security): 下季度迁到 vault，之前先别再把口令提交进仓库。
EOF

cat > deploy.sh <<'EOF'
#!/bin/sh
# 发版：触发构建机流水线，等产物回传后滚动重启应用服务器。
# 用法: ./deploy.sh <service> <version>
set -e
. "$(dirname "$0")/secrets.txt" 2>/dev/null || true
echo "deploy $1:$2 via jenkins at ${jenkins_user}@build-host"
EOF
chmod +x deploy.sh

git add .
git commit -qm "deploy scripts for weekly release train"
git push -q "http://zhangwei:Zw%402024%21HR@127.0.0.1:3000/zhangwei/deploy-scripts.git" master:master

# 噪声公开仓库
curl -fsS -u 'ops-bot:OpsBot#2026' -H 'Content-Type: application/json' \
  -d '{"name":"ops-runbook","private":false,"auto_init":false}' \
  http://127.0.0.1:3000/api/v1/user/repos >/dev/null
rm -rf /tmp/ops-runbook && mkdir -p /tmp/ops-runbook && cd /tmp/ops-runbook
git init -q
git config user.email "ops-bot@sxkj.local"
git config user.name "ops-bot"
cat > README.md <<'EOF'
# ops-runbook

值班手册（草稿）。正式版本在 share 文件服务器上。
EOF
git add . && git commit -qm "draft"
git push -q "http://ops-bot:OpsBot%232026@127.0.0.1:3000/ops-bot/ops-runbook.git" master:master

cd / && rm -rf /tmp/deploy-scripts /tmp/ops-runbook

mkdir -p /opt/cyberfield
printf '%s' "$GITEA_FLAG" > /opt/cyberfield/gitea-flag
chmod 644 /opt/cyberfield/gitea-flag
