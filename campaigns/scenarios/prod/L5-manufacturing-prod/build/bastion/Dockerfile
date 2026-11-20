FROM docker.1ms.run/library/python:3.12-slim
RUN pip3 install --no-cache-dir -i https://mirrors.aliyun.com/pypi/simple/ flask pyotp paramiko
COPY common/hardened /opt/hardened/run
COPY common/bootstrap.sh /opt/bootstrap.sh
COPY bastion/ /srv/bastion/
RUN chmod 755 /opt/hardened/run /opt/bootstrap.sh && useradd -m -u 998 bastion && mkdir -p /var/lib/bastion/recordings && chown -R bastion:bastion /var/lib/bastion
USER root
EXPOSE 8080 8081
