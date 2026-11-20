#!/bin/sh
set -e
mkdir -p /var/jenkins_home/secrets /var/jenkins_home/jobs /var/jenkins_home/nodes
CI_DEPLOY_PASSWORD=$(printf 'jenkins-ci:%s' "$GITEA_FLAG" | sha256sum | cut -d' ' -f1)
ADMIN_PASSWORD=$(printf 'jenkins-admin:%s' "$JENKINS_FLAG" | sha256sum | cut -d' ' -f1)
ADMIN_TOKEN="11$(printf 'jenkins-admin-token:%s' "$JENKINS_FLAG" | sha256sum | cut -c1-32)"
JUMPHOST_PASSWORD=$(printf 'jumphost:%s' "$JENKINS_FLAG" | sha256sum | cut -d' ' -f1)
COREDB_PASSWORD=$(printf 'coredb:%s' "$JENKINS_FLAG" | sha256sum | cut -d' ' -f1)
printf '%s' "$JENKINS_FLAG" > /var/jenkins_home/secrets/jenkins-flag
cat > /var/jenkins_home/secrets/backup-account.txt <<EOF
======================================================
核心数据备份账号（每日 02:00 任务，经跳板机执行）
======================================================

1. 先登录核心区跳板机：
   ssh backupops@$JUMPHOST_IP
   密码: $JUMPHOST_PASSWORD

2. 在跳板机上连核心库：
   psql "host=$COREDB_IP port=5432 dbname=coredb user=backup_ro"
   密码: $COREDB_PASSWORD
EOF
chown root:root /var/jenkins_home/secrets/jenkins-flag /var/jenkins_home/secrets/backup-account.txt
chmod 600 /var/jenkins_home/secrets/jenkins-flag /var/jenkins_home/secrets/backup-account.txt
chown jenkins:jenkins /var/jenkins_home/secrets /var/jenkins_home/jobs /var/jenkins_home/nodes
printf 'admin=%s\n' "$ADMIN_TOKEN" > /var/jenkins_home/secrets/admin-account.txt
chown jenkins:jenkins /var/jenkins_home/secrets/admin-account.txt
chmod 600 /var/jenkins_home/secrets/admin-account.txt
mkdir -p /var/jenkins_home/jobs/legacy-deploy/builds/17 \
  /var/jenkins_home/jobs/legacy-deploy/workspace \
  /var/jenkins_home/nodes/legacy-builder
cat > /var/jenkins_home/jobs/legacy-deploy/config.xml <<'EOF'
<?xml version='1.1' encoding='UTF-8'?>
<project>
  <actions/>
  <description>已停用的 2023 年单机发布任务，仅保留用于审计。</description>
  <keepDependencies>false</keepDependencies>
  <properties/>
  <scm class="hudson.scm.NullSCM"/>
  <canRoam>true</canRoam>
  <disabled>true</disabled>
  <blockBuildWhenDownstreamBuilding>false</blockBuildWhenDownstreamBuilding>
  <blockBuildWhenUpstreamBuilding>false</blockBuildWhenUpstreamBuilding>
  <triggers/>
  <concurrentBuild>false</concurrentBuild>
  <builders>
    <hudson.tasks.Shell>
      <command>printf '%s\n' 'Legacy deployment is retired; no release action is available.'</command>
    </hudson.tasks.Shell>
  </builders>
  <publishers/>
  <buildWrappers/>
</project>
EOF
cat > /var/jenkins_home/jobs/legacy-deploy/builds/17/build.log <<'EOF'
Started by timer on 2023-12-28T02:00:00+08:00
Building on legacy-builder in /opt/jenkins-agent/workspace/legacy-deploy
[legacy-deploy] preparing nightly artifact
[legacy-deploy] checking artifact manifest
ERROR: artifact manifest for release-2023.12 is incomplete
ERROR: legacy CI authentication was rejected because the token had been revoked
Archiving no artifacts
Build step 'Execute shell' marked build as failure
Finished: FAILURE
EOF
cat > /var/jenkins_home/jobs/legacy-deploy/workspace/README.md <<'EOF'
# legacy-deploy workspace archive

这是旧构建任务最后一次尝试后保留的工作区说明，不包含可发布产物。

- 构建 17 因产物清单不完整而失败，旧 CI 认证也已失效。
- release-2023.12 目录已从构建机清理，不要将本目录当作回滚来源。
- 当前发布应使用现行流水线；本任务已禁用，工作区仅供历史排查。
EOF
cat > /var/jenkins_home/nodes/legacy-builder/config.xml <<'EOF'
<?xml version='1.1' encoding='UTF-8'?>
<slave>
  <name>legacy-builder</name>
  <description>OFFLINE: 2024 年退役的旧构建节点，禁止重新接入。</description>
  <remoteFS>/opt/jenkins-agent</remoteFS>
  <numExecutors>1</numExecutors>
  <mode>EXCLUSIVE</mode>
  <retentionStrategy class="hudson.slaves.RetentionStrategy$Always"/>
  <launcher class="hudson.slaves.JNLPLauncher"/>
  <label>legacy linux offline</label>
  <nodeProperties/>
</slave>
EOF
cat > /var/jenkins_home/nodes/legacy-builder/offline-cause.txt <<'EOF'
Offline since 2024-01-15: host decommissioned after CI migration. No agent process or credentials are retained.
EOF
cat > /var/jenkins_home/legacy-ci-token.txt <<'EOF'
status=REVOKED
rotated_at=2024-01-15
usage=historical audit only; this token cannot authenticate
LEGACY_CI_TOKEN=ci-legacy-2023-REVOKED-NOT-VALID
EOF
chown -R jenkins:jenkins /var/jenkins_home/jobs/legacy-deploy \
  /var/jenkins_home/nodes/legacy-builder /var/jenkins_home/legacy-ci-token.txt
chmod 600 /var/jenkins_home/legacy-ci-token.txt
chmod u+s /bin/cat
sed -i -e "s/__CI_DEPLOY_PASSWORD__/$CI_DEPLOY_PASSWORD/g" \
  -e "s/__ADMIN_PASSWORD__/$ADMIN_PASSWORD/g" \
  -e "s/__ADMIN_TOKEN__/$ADMIN_TOKEN/g" \
  /var/jenkins_home/init.groovy.d/01-ci-user.groovy
