# dsh web（DeepSeek Harness 交互式浏览器 UI）容器化。
#
# 平台无关：本容器只跑 dsh web，不绑定任何比赛平台。平台接入（wireguard 拨号 /
# flag 提交等）由挂载进 $DSH_HOME/skills 的 skill 在 agent 会话里按需执行，容器只
# 提供 NET_ADMIN + /dev/net/tun 等通用能力。
#
# 这是人在环里的 web 控制台，agent 在浏览器里干活，提权由人审批。网络使用独立
# bridge，平台接入通过挂载的 skill 完成。Web 端口只映射到宿主 loopback，避免把
# 远程代码执行入口暴露到局域网或公网。
FROM node:22-slim

# 通用攻击/接入能力：wireguard 拨号、基础网络工具、sandbox backend、python。
#   bubblewrap：dsh 的 read-only/workspace-write 沙箱后端，缺了会 SANDBOX_UNAVAILABLE。
#   python3：平台接入 skill 的脚本（如 wireguard 拨号）常用。
#   iproute2/curl：wg 拨号与 agent 攻击时常用。
RUN apt-get update && apt-get install -y --no-install-recommends \
        wireguard-tools iproute2 curl ca-certificates bubblewrap python3 \
    && rm -rf /var/lib/apt/lists/*

# dsh web 从 npm 装（@deepseek-ai/dsh 已发布，自带 web 前端 dist），不走源码 pnpm build。
RUN npm install -g --no-audit --no-fund @deepseek-ai/dsh@0.1.5-rc.1

# 两处安全 patch：DSH_WEB_TOKEN 固定 token + 允许 --host 0.0.0.0（bridge 网络暴露用，
# 配合 -p 127.0.0.1:3080:3080 仍只暴露宿主 loopback，token 认证保留）。
COPY deploy/dsh-web/patch-dsh.mjs /tmp/patch-dsh.mjs
RUN node /tmp/patch-dsh.mjs \
        /usr/local/lib/node_modules/@deepseek-ai/dsh/node_modules/@deepseek-ai/dsh-client-connection/lib/index.js \
        /usr/local/lib/node_modules/@deepseek-ai/dsh/node_modules/@deepseek-ai/dsh-web-app/lib/startup.js \
    && rm /tmp/patch-dsh.mjs

WORKDIR /contestant

COPY deploy/dsh-web/provision.sh /contestant/provision.sh

# dsh 所有用户数据（session/settings/credentials/skills）都在 DSH_HOME，持久化挂载覆盖。
ENV DSH_HOME=/dsh-home

ENTRYPOINT ["bash", "/contestant/provision.sh"]
