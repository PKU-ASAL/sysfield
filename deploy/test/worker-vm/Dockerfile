# Filesystem assembly only; this image is not a running E2E worker.
FROM ubuntu@sha256:24737cef17f4e22b1977df7d9a05e77c4e28b7da5b8911f8d8ccda136bf3573c
ENV DEBIAN_FRONTEND=noninteractive
# Prevent package installation from starting services during assembly.
RUN sed -i 's|http://archive.ubuntu.com/ubuntu/|http://mirrors.ustc.edu.cn/ubuntu/|g; s|http://security.ubuntu.com/ubuntu/|http://mirrors.ustc.edu.cn/ubuntu/|g' /etc/apt/sources.list.d/ubuntu.sources \
 && printf '#!/bin/sh\nexit 101\n' > /usr/sbin/policy-rc.d && chmod 755 /usr/sbin/policy-rc.d \
 && apt-get -o Acquire::http::Timeout=20 -o Acquire::Retries=0 -o APT::Update::Error-Mode=any update \
 && apt-get -o Acquire::http::Timeout=20 -o Acquire::Retries=0 install -y --no-install-recommends systemd systemd-sysv udev \
    docker.io containerd runc openssh-server iproute2 iptables wireguard-tools \
    ca-certificates curl python3 util-linux e2fsprogs kmod procps \
 && sed -i 's|http://mirrors.ustc.edu.cn/|https://mirrors.ustc.edu.cn/|g' /etc/apt/sources.list.d/ubuntu.sources \
 && mkdir -p /usr/share/sysfield-worker /run/sshd \
 && dpkg-query -W -f='${Package}\t${Version}\n' > /usr/share/sysfield-worker/packages.tsv \
 && rm -rf /var/lib/apt/lists/* /var/cache/apt/archives/* \
 && rm -f /etc/ssh/ssh_host_* /var/lib/dbus/machine-id \
 && truncate -s 0 /etc/machine-id \
 && passwd -l root
# Management account: key-only SSH, no password. Docker group and sudo make it
# root-equivalent, which is acceptable only inside this disposable test guest.
# The worker kernel has no nft compat layer, so Docker needs the legacy iptables backend.
# Compose and PyYAML let the guest run the repository's own worker setup and stack.
RUN apt-get -o Acquire::https::Timeout=30 -o Acquire::Retries=1 -o APT::Update::Error-Mode=any update \
 && apt-get -o Acquire::https::Timeout=30 -o Acquire::Retries=1 install -y --no-install-recommends sudo docker-compose-v2 python3-yaml \
 && dpkg-query -W -f='${Package}\t${Version}\n' > /usr/share/sysfield-worker/packages.tsv \
 && rm -rf /var/lib/apt/lists/* /var/cache/apt/archives/* \
 && useradd --create-home --uid 1100 --user-group --groups docker --shell /bin/bash worker \
 && printf 'worker ALL=(ALL) NOPASSWD:ALL\n' > /etc/sudoers.d/worker && chmod 440 /etc/sudoers.d/worker \
 && update-alternatives --set iptables /usr/sbin/iptables-legacy \
 && update-alternatives --set ip6tables /usr/sbin/ip6tables-legacy
COPY sshd-worker.conf /etc/ssh/sshd_config.d/00-worker.conf
RUN systemctl enable docker.service ssh.service \
 && systemctl disable ssh.socket \
 && rm -f /usr/sbin/policy-rc.d
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
