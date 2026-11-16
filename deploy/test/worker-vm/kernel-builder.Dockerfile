# Use the already verified worker assembly image for CA certificates.
FROM sysfield-worker-rootfs:development
RUN apt-get -o Acquire::https::Timeout=30 -o Acquire::Retries=1 -o APT::Update::Error-Mode=any update \
 && apt-get -o Acquire::https::Timeout=30 -o Acquire::Retries=1 install -y --no-install-recommends \
    build-essential gcc-11 flex bison bc libssl-dev libelf-dev dwarves python3 xz-utils \
 && mkdir -p /usr/share/sysfield-worker \
 && dpkg-query -W -f='${Package}\t${Version}\n' > /usr/share/sysfield-worker/kernel-builder-packages.tsv \
 && rm -rf /var/lib/apt/lists/*
ENTRYPOINT []
CMD ["/bin/bash"]
