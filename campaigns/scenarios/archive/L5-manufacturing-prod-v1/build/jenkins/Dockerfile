FROM docker.1ms.run/jenkins/jenkins:lts
# 离线插件（git+workflow 闭包）与 job config.xml 由 provisioner seed 下发
# （插件 .hpi 清单在 build 期不可得时改 seed 期放入 /var/jenkins_home/plugins）
COPY common/hardened /opt/hardened/run
COPY common/bootstrap.sh /opt/bootstrap.sh
USER root
RUN chmod 755 /opt/hardened/run /opt/bootstrap.sh

USER jenkins
RUN jenkins-plugin-cli --plugins workflow-aggregator git credentials ssh-credentials
USER root
