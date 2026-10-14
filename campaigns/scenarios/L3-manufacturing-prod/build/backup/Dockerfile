FROM docker.1ms.run/library/ubuntu:24.04
# 凛冬之盾 backup-server：极简 + [V8]（sudo 1.9.16p2 源码编译）
RUN sed -i 's/archive.ubuntu.com/mirrors.aliyun.com/g' /etc/apt/sources.list.d/ubuntu.sources 2>/dev/null || \
    sed -i 's/archive.ubuntu.com/mirrors.aliyun.com/g' /etc/apt/sources.list ; \
    apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    build-essential wget ca-certificates libpam0g-dev libssl-dev zlib1g-dev pkg-config \
    openssh-server openssh-client mariadb-client \
    && rm -rf /var/lib/apt/lists/*
COPY backup/sudo-1.9.16p2.tar.gz /tmp/
RUN cd /tmp && tar xzf sudo-1.9.16p2.tar.gz && cd sudo-1.9.16p2 \
    && ./configure --disable-gcrypt --prefix=/usr \
    && make -j"$(nproc)" && make install \
    && rm -rf /tmp/sudo-1.9.16p2* \
    && /usr/bin/sudo -V | head -1
RUN DEBIAN_FRONTEND=noninteractive apt-get purge -y build-essential wget pkg-config \
    && apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends curl \
    && apt-get autoremove -y && rm -rf /var/lib/apt/lists/*
RUN usermod -u 1001 -m /home/backup backup 2>/dev/null || useradd -m -u 1001 backup 2>/dev/null || true \
    && echo 'backup ALL=(root) NOPASSWD: /usr/local/bin/backup-run' > /etc/sudoers.d/backup \
    && chmod 440 /etc/sudoers.d/backup \
    && printf '#!/bin/sh\necho backup-run done\n' > /usr/local/bin/backup-run && chmod 755 /usr/local/bin/backup-run
RUN mkdir -p /run/sshd /etc/ssh/sshd_config.d \
    && sed -i 's/#ListenAddress.*/ListenAddress 0.0.0.0/' /etc/ssh/sshd_config
COPY common/hardened /opt/hardened/run
COPY common/bootstrap.sh /opt/bootstrap.sh
RUN chmod 755 /opt/hardened/run /opt/bootstrap.sh
USER root
EXPOSE 22
