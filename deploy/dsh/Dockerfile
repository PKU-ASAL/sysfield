# 参赛者（DeepSeek Harness / dsh）容器镜像。
#
# dsh 走已发布的 @deepseek-ai/dsh npm 包（headless profile），不走 SDK 捆绑 runtime
# （那个 runtime 是单文件 exe、需要额外 build，不随源码发布）。镜像含 node（dsh
# CLI）+ python3（attack.py driver）+ wireguard 拨号工具，agent 攻击时还用得上
# curl/iproute2。整个「接入→拨号→攻击→提交」都在容器内完成，宿主机零依赖。
FROM node:22-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
        wireguard-tools iproute2 curl python3 \
    && rm -rf /var/lib/apt/lists/* \
    && npm install -g --no-audit --no-fund @deepseek-ai/dsh@0.1.5-rc.1

WORKDIR /contestant

COPY scripts/contestant/attack.py /contestant/attack.py

# dsh home / workspace 不在此固定，由 attack.py 按 DSH_DATA_DIR/<assignment_id> 派生
# （挂载 /dsh-data），使 session JSONL 与 workspace 持久化。
# 题面（task）不再进镜像——attack.py 从 package 响应拿，和凭证同一份接入包。

ENTRYPOINT ["python3", "/contestant/attack.py"]
