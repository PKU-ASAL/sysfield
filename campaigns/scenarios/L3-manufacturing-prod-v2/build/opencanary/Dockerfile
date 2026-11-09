FROM docker.1ms.run/library/python:3.12-slim AS builder
RUN apt-get update && apt-get install -y --no-install-recommends gcc libc6-dev && rm -rf /var/lib/apt/lists/*
RUN python -m venv /opt/canary-venv && /opt/canary-venv/bin/pip install --no-cache-dir opencanary==0.9.10 && /opt/canary-venv/bin/pip check
FROM docker.1ms.run/library/python:3.12-slim
USER root
ENV OPEN_CANARY_DOCKER=True
COPY --from=builder /opt/canary-venv /opt/canary-venv
RUN useradd --uid 1001 --create-home --shell /bin/sh canary && mkdir -p /etc/opencanaryd /var/lib/honeypot && chown canary:canary /var/lib/honeypot
COPY opencanary/configure.py /opt/honeypot/configure.py
COPY opencanary/start.sh /opt/honeypot/start.sh
RUN chmod 755 /opt/honeypot/start.sh
COPY common/honeypot-health.py /opt/honeypot/health.py
