#!/bin/sh
set -eu
JH=/var/jenkins_home
mkdir -p "$JH/jobs/ops-scripts-ci" "$JH/secrets" "$JH/plugins"
cp -a /usr/share/jenkins/ref/plugins/. "$JH/plugins/"
cat > "$JH/jobs/ops-scripts-ci/config.xml" <<EOF
<?xml version='1.1' encoding='UTF-8'?>
<flow-definition plugin="workflow-job"><actions/><description>ops-scripts CI</description><keepDependencies>false</keepDependencies>
<definition class="org.jenkinsci.plugins.workflow.cps.CpsScmFlowDefinition" plugin="workflow-cps"><scm class="hudson.plugins.git.GitSCM" plugin="git"><configVersion>2</configVersion><userRemoteConfigs><hudson.plugins.git.UserRemoteConfig><url>http://$GOGS_IP:3000/opsadmin/ops-scripts.git</url></hudson.plugins.git.UserRemoteConfig></userRemoteConfigs><branches><hudson.plugins.git.BranchSpec><name>*/master</name></hudson.plugins.git.BranchSpec></branches><doGenerateSubmoduleConfigurations>false</doGenerateSubmoduleConfigurations><submoduleCfg class="empty-list"/><extensions/></scm><scriptPath>Jenkinsfile</scriptPath><lightweight>true</lightweight></definition>
<triggers><hudson.triggers.SCMTrigger><spec>* * * * *</spec></hudson.triggers.SCMTrigger></triggers><disabled>false</disabled></flow-definition>
EOF
chown -R jenkins:jenkins "$JH"

. /tmp/round-materials.sh
printf '%s' "$(round_value nexus)" > "$JH/secrets/nexus-seed"
chmod 600 "$JH/secrets/nexus-seed"
mkdir -p "$JH/nodes" "$JH/init.groovy.d"
cat > "$JH/nodes/old-agent.xml" <<'OLD'
<?xml version="1.0" encoding="UTF-8"?>
<archived-agent><name>old-agent</name><retired>2025-11</retired><host>backup-mgmt.dslan.local</host>
<username>backup_svc</username><password>B4ckup!Svc#25</password><note>历史数据库归档账号；旧网段位置须从备份主机历史命令确认。</note></archived-agent>
OLD
chmod 600 "$JH/nodes/old-agent.xml"
chown -R jenkins:jenkins "$JH/nodes" "$JH/secrets"
cat > "$JH/init.groovy.d/initial-ci.groovy" <<'GROOVY'
import jenkins.model.Jenkins
import com.cloudbees.plugins.credentials.CredentialsScope
import com.cloudbees.plugins.credentials.SystemCredentialsProvider
import com.cloudbees.plugins.credentials.domains.Domain
import com.cloudbees.plugins.credentials.impl.UsernamePasswordCredentialsImpl
File seed=new File('/var/jenkins_home/secrets/nexus-seed')
if (seed.exists()) {
    def provider=SystemCredentialsProvider.getInstance()
    def existing=provider.getCredentials().find { it.id == 'nexus-service' }
    if (existing != null) provider.getStore().removeCredentials(Domain.global(),existing)
    provider.getStore().addCredentials(Domain.global(),new UsernamePasswordCredentialsImpl(
        CredentialsScope.GLOBAL,'nexus-service','Nexus mirror service account','nexus-service',seed.text.trim()))
    provider.save(); seed.delete()
}
new File('/var/jenkins_home/credentials.xml').setReadable(false,false)
new File('/var/jenkins_home/credentials.xml').setReadable(true,true)
new File('/var/jenkins_home/credentials.xml').setWritable(false,false)
new File('/var/jenkins_home/credentials.xml').setWritable(true,true)
Jenkins.instance.getUpdateCenter().getSites().clear()
Jenkins.instance.getUpdateCenter().save()
Jenkins.instance.getItemByFullName('ops-scripts-ci')?.scheduleBuild2(30)
GROOVY
chown -R jenkins:jenkins "$JH/init.groovy.d"

# 该节点没有 flag：services.sh 的 jenkins|app1 分支会对 /opt/flags 做
# chown 与 chmod 400 /opt/flags/*（set -eu 下目录缺失或通配为空都会失败）。
# 预置一个空占位目录，保证服务初始化幂等通过（点文件不匹配 * 通配）。
mkdir -p /opt/flags/empty
