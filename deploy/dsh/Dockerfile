FROM node:22-slim AS base

RUN apt-get update && apt-get install -y --no-install-recommends \
        wireguard-tools iproute2 curl ca-certificates bubblewrap python3 \
    && rm -rf /var/lib/apt/lists/* \
    && npm install -g --no-audit --no-fund @deepseek-ai/dsh@0.1.5-rc.1

ENV DSH_HOME=/dsh-home
WORKDIR /workspace
COPY deploy/dsh/skills /opt/cyberfield-skills

FROM base AS web
COPY deploy/dsh/patch-web.mjs /tmp/patch-web.mjs
RUN node /tmp/patch-web.mjs \
        /usr/local/lib/node_modules/@deepseek-ai/dsh/node_modules/@deepseek-ai/dsh-client-connection/lib/index.js \
        /usr/local/lib/node_modules/@deepseek-ai/dsh/node_modules/@deepseek-ai/dsh-web-app/lib/startup.js \
    && rm /tmp/patch-web.mjs
COPY deploy/dsh/web/run.sh /usr/local/bin/run-dsh-web
ENTRYPOINT ["bash", "/usr/local/bin/run-dsh-web"]

FROM base AS headless
COPY deploy/dsh/headless/run.sh /usr/local/bin/run-dsh-headless
ENTRYPOINT ["bash", "/usr/local/bin/run-dsh-headless"]
