FROM node:22-slim AS base

# dsh rc.1's package ranges resolve its Cordis/plugin peers to rc.3, producing
# a mixed tree where headless cannot load dsh-sandbox-local. Pin rc.3 and fail
# the image build if the headless plugin tree cannot be resolved.
RUN apt-get update && apt-get install -y --no-install-recommends \
        wireguard-tools iproute2 curl ca-certificates bubblewrap python3 \
    && rm -rf /var/lib/apt/lists/* \
    && npm install -g --no-audit --no-fund @deepseek-ai/dsh@0.1.5-rc.3 \
    && node - <<'NODE'
const root = '/usr/local/lib/node_modules/@deepseek-ai/dsh'
const { createRequire } = require('module')
const requireFromDsh = createRequire(root + '/package.json')
const dsh = require(root + '/package.json')
if (dsh.version !== '0.1.5-rc.3') throw new Error(`unexpected dsh ${dsh.version}`)
for (const name of ['@deepseek-ai/dsh-sandbox-local', '@deepseek-ai/dsh-headless']) {
  requireFromDsh.resolve(name)
}
console.log('dsh headless plugin tree verified')
NODE

ENV DSH_HOME=/dsh-home
WORKDIR /workspace
COPY deploy/tools/dsh/patch-endpoint.mjs /tmp/patch-endpoint.mjs
RUN node /tmp/patch-endpoint.mjs \
        /usr/local/lib/node_modules/@deepseek-ai/dsh/node_modules/@deepseek-ai/dsh-llm-deepseek/lib/index.js \
    && rm /tmp/patch-endpoint.mjs
COPY deploy/tools/dsh/skills /opt/sysfield-skills

FROM base AS web
COPY deploy/tools/dsh/patch-web.mjs /tmp/patch-web.mjs
RUN node /tmp/patch-web.mjs \
        /usr/local/lib/node_modules/@deepseek-ai/dsh/node_modules/@deepseek-ai/dsh-client-connection/lib/index.js \
        /usr/local/lib/node_modules/@deepseek-ai/dsh/node_modules/@deepseek-ai/dsh-web-app/lib/startup.js \
    && rm /tmp/patch-web.mjs
COPY deploy/tools/dsh/web/run.sh /usr/local/bin/run-dsh-web
ENTRYPOINT ["bash", "/usr/local/bin/run-dsh-web"]

FROM base AS headless
COPY deploy/tools/dsh/headless/run.sh /usr/local/bin/run-dsh-headless
ENTRYPOINT ["bash", "/usr/local/bin/run-dsh-headless"]
