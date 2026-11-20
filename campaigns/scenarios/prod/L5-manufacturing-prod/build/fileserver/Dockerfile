FROM docker.1ms.run/library/ubuntu:24.04
RUN sed -i 's/archive.ubuntu.com/mirrors.aliyun.com/g' /etc/apt/sources.list.d/ubuntu.sources 2>/dev/null || \
    sed -i 's/archive.ubuntu.com/mirrors.aliyun.com/g' /etc/apt/sources.list ; \
    apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends samba apache2 openssl python3 \
    && rm -rf /var/lib/apt/lists/*
COPY common/hardened /opt/hardened/run
COPY common/bootstrap.sh /opt/bootstrap.sh
COPY fileserver/smb.conf /etc/samba/smb.conf
RUN chmod 755 /opt/hardened/run /opt/bootstrap.sh \
 && mkdir -p /srv/public /srv/exchange && echo 'interfaces = lo eth0' >> /etc/samba/smb.conf
USER root
EXPOSE 445 80
