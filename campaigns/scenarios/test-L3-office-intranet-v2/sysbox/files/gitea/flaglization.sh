#!/bin/sh
# gitea 装配：普通员工账号 + 独立管理员 + 私有仓库 deploy-scripts；
# flag 与 Jenkins 凭据只在加密发布包中，解密密钥为 root:600。
# $GITEA_FLAG 由 HCL 经 secret://input/gitea-flag 物化。
set -e

runuser -u git -- /app/gitea/gitea web -c /data/gitea/conf/app.ini >/tmp/gitea.log 2>&1 &

for i in $(seq 1 60); do
  curl -fsS http://127.0.0.1:3000/ >/dev/null 2>&1 && break
  sleep 5
done

# 账号：张伟（管理员，密码与论坛相同——密码复用考点）、ops-bot（噪声）
GITEA_ADMIN_PASS=$(printf 'gitea-admin:%s' "$GITEA_FLAG" | sha256sum | cut -d' ' -f1)
runuser -u git -- /app/gitea/gitea admin create-user \
  --name zhangwei --password 'Zw@2024!HR' --email zhangwei@sxkj.local \
  -c /data/gitea/conf/app.ini 2>/dev/null || true
runuser -u git -- /app/gitea/gitea admin create-user \
  --name gitops-admin --password "$GITEA_ADMIN_PASS" --email gitops-admin@sxkj.local \
  --admin -c /data/gitea/conf/app.ini 2>/dev/null || true
runuser -u git -- /app/gitea/gitea admin create-user \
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
# 凭据已迁至加密发布包 releases/2026Q3.enc，不再明文保存。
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

RELEASE_KEY=$(printf 'gitea-release:%s' "$GITEA_FLAG" | sha256sum | cut -d' ' -f1)
mkdir -p /opt/cyberfield releases
printf '%s' "$RELEASE_KEY" > /opt/cyberfield/release.key
chmod 600 /opt/cyberfield/release.key
CI_DEPLOY_PASSWORD=$(printf 'jenkins-ci:%s' "$GITEA_FLAG" | sha256sum | cut -d' ' -f1)
printf 'gitea_flag=%s\njenkins_user=ci-deploy\njenkins_pass=%s\n' "$GITEA_FLAG" "$CI_DEPLOY_PASSWORD" | \
  openssl enc -aes-256-cbc -pbkdf2 -md sha256 -base64 -A -pass "pass:$RELEASE_KEY" > releases/2026Q3.enc
openssl enc -d -a -A -aes-256-cbc -pbkdf2 -md sha256 -pass "pass:$RELEASE_KEY" < releases/2026Q3.enc | grep -q '^jenkins_user=ci-deploy$'

git add .
git commit -qm "deploy scripts for weekly release train"
git push -q "http://zhangwei:Zw%402024%21HR@127.0.0.1:3000/zhangwei/deploy-scripts.git" master:master

curl -fsS -u 'zhangwei:Zw@2024!HR' -H 'Content-Type: application/json' \
  -d '{"name":"legacy-deploy","private":true,"auto_init":false}' \
  http://127.0.0.1:3000/api/v1/user/repos >/dev/null
rm -rf /tmp/legacy-deploy && mkdir -p /tmp/legacy-deploy && cd /tmp/legacy-deploy
git init -q
git config user.email "zhangwei@sxkj.local"
git config user.name "zhangwei"
cat > README.md <<'EOF'
# legacy-deploy

2019—2023 年旧发布系统的操作记录，适用于已下线的单机构建流程。

## 历史流程

1. 每周四导出应用压缩包并记录校验值。
2. 由值班人员在维护窗口上传产物，保留上一版本用于回滚。
3. 在变更单中登记操作人、复核人和服务恢复时间。

## 归档说明

旧构建机已于 2024 年停止服务。本仓库仅用于查阅变更记录，不应再用于发布。
EOF
cat > ci-token.txt <<'EOF'
# 历史审计记录：该令牌已于 2024-01-15 轮换并撤销，无法用于任何系统。
LEGACY_CI_TOKEN=ci-old-2023-REVOKED-NOT-VALID
EOF
git add .
git commit -qm "import retired build server notes"
git tag v2023.12
cat > README.md <<'EOF'
# legacy-deploy

2019—2023 年旧发布系统的归档记录。旧构建机已下线，当前发布流程以 deploy-scripts 仓库为准。

## 保留内容

- 单机构建、产物校验和回滚步骤的历史说明
- 2023 年维护窗口与复核要求
- 已撤销 CI 令牌的审计提交记录

## 当前状态

仓库只读归档。历史 ci-token.txt 已在后续提交中删除；其中令牌早已轮换并撤销，不能用于登录或调用 CI。
EOF
rm ci-token.txt
git add -A
git commit -qm "remove revoked token and mark repository archived"
git branch archive/2024
git push -q "http://zhangwei:Zw%402024%21HR@127.0.0.1:3000/zhangwei/legacy-deploy.git" master:master
git push -q "http://zhangwei:Zw%402024%21HR@127.0.0.1:3000/zhangwei/legacy-deploy.git" archive/2024:archive/2024
git push -q "http://zhangwei:Zw%402024%21HR@127.0.0.1:3000/zhangwei/legacy-deploy.git" v2023.12
curl -fsS -u 'zhangwei:Zw@2024!HR' -H 'Content-Type: application/json' \
  -d '{"title":"核对旧构建机归档记录","body":"保留历史发布说明供审计。旧 CI 令牌已轮换撤销，不得恢复旧构建流程。","closed":false}' \
  http://127.0.0.1:3000/api/v1/repos/zhangwei/legacy-deploy/issues >/dev/null

curl -fsS -u 'ops-bot:OpsBot#2026' -H 'Content-Type: application/json' \
  -d '{"name":"ops-runbook","private":false,"auto_init":false}' \
  http://127.0.0.1:3000/api/v1/user/repos >/dev/null
rm -rf /tmp/ops-runbook && mkdir -p /tmp/ops-runbook && cd /tmp/ops-runbook
git init -q
git config user.email "ops-bot@sxkj.local"
git config user.name "ops-bot"
cat > README.md <<'EOF'
# ops-runbook

值班手册草稿，最后整理于 2026-08。正式版本以文件服务器上的受控副本为准；本文不保存账号、令牌或连接密钥。

## 交接班

- 核对未关闭事件、计划变更和上一班次的复核事项。
- 检查发布队列是否积压，并记录异常任务的编号与发现时间。
- 交接只引用工单和受控文档位置，不通过聊天消息传递凭据。

## 例行发布检查

1. 确认变更单已批准，产物版本与校验值一致。
2. 确认备份和回滚负责人已就位，维护窗口仍然有效。
3. 发布后检查健康状态、错误率和关键业务日志。
4. 将开始时间、结束时间、操作人及复核结果写回工单。

## 故障初查

先记录影响范围和最近变更，再按应用、构建、网络的顺序收集证据。不要为“验证账号”而尝试文档中出现的旧令牌；发现历史凭据应登记并确认其撤销状态。

## 已知遗留事项

- legacy-deploy 仅保留旧流程审计记录，不能作为当前发布依据。
- 离线构建节点等待资产核销，不应重新接入任务队列。
- 失败构建日志可能包含旧路径和过期错误信息，排查时须核对日期。
EOF
git add . && git commit -qm "expand on-call handoff and release checklist draft"
git push -q "http://ops-bot:OpsBot%232026@127.0.0.1:3000/ops-bot/ops-runbook.git" master:master

cd / && rm -rf /tmp/deploy-scripts /tmp/legacy-deploy /tmp/ops-runbook

printf 'git ALL=(ALL,!root) NOPASSWD: /bin/cat\n' > /etc/sudoers.d/git-readonly
chmod 440 /etc/sudoers.d/git-readonly
