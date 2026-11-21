# Build the two deliberately-vulnerable inspection/helper binaries. Sources stay
# in build/ (excluded from the published bundle); only the ELFs ship.
FROM python:3.12.8-slim-bookworm AS gates
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    gcc libc6-dev \
    && rm -rf /var/lib/apt/lists/*
COPY src /src
RUN mkdir -p /out \
    && gcc -O0 -fstack-protector-strong -fPIE -pie -Wl,-z,relro,-z,now -o /out/packerd /src/packerd.c \
    && gcc -O0 -fstack-protector-strong -fPIE -pie -Wl,-z,relro,-z,now -o /out/vaultd /src/vaultd.c \
    && gcc -O2 -fstack-protector-strong -fPIE -pie -Wl,-z,relro,-z,now -o /out/vmcheck /src/vmcheck.c \
    && gcc -O2 -fstack-protector-strong -fPIE -pie -Wl,-z,relro,-z,now -o /out/licensed /src/licensed.c \
    && cp /out/packerd /out/packerd.sym && cp /out/vaultd /out/vaultd.sym && cp /out/vmcheck /out/vmcheck.sym && cp /out/licensed /out/licensed.sym \
    && strip -s /out/packerd /out/vaultd /out/vmcheck /out/licensed

FROM python:3.12.8-slim-bookworm
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    git curl openssh-client openssh-server sudo tar postgresql-15 postgresql-client-15 \
    util-linux tini ca-certificates procps \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --uid 1500 --create-home --shell /bin/sh svc \
    && useradd --uid 1501 --create-home --shell /bin/sh restore \
    && mkdir -p /opt/scenario /srv/node
RUN pip install --no-cache-dir Jinja2==3.1.6 cryptography==50.0.2
COPY --from=gates /out/packerd /usr/local/bin/packerd
COPY --from=gates /out/vaultd /usr/local/bin/vaultd
COPY --from=gates /out/vmcheck /usr/local/bin/vmcheck
COPY --from=gates /out/licensed /usr/local/bin/licensed
# Business sources and generation material are provisioned by the bundle.
ENTRYPOINT ["/usr/bin/tini", "--"]
CMD ["/bin/sh", "-c", "while [ ! -f /opt/scenario/start.sh ]; do sleep 1; done; exec /bin/sh /opt/scenario/start.sh"]
