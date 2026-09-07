# 参赛者（DeepSeek Harness / dsh）容器镜像。
#
# dsh 走 SDK 捆绑 runtime：`pip install deepseek-harness-sdk` 连带装上
# `deepseek-harness-runtime-bin`（manylinux 原生 wheel，含单文件 dsh 可执行），
# 普通 SDK 运行不需要系统 Node.js、不挂源码树。镜像只含 python + SDK +
# wireguard 拨号工具 + driver 脚本。
FROM python:3.12-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
        wireguard-tools iproute2 curl \
    && rm -rf /var/lib/apt/lists/* \
    && pip install --no-cache-dir deepseek-harness-sdk

WORKDIR /contestant

COPY scripts/contestant/attack.py /contestant/attack.py
# 默认题面（L1）；compose 挂载全部赛题到 /scenarios，运行时用 CONTESTANT_METADATA 覆盖。
COPY campaigns/scenarios/test-L1-struts2-rce/metadata.yaml /contestant/metadata.yaml

# dsh home / workspace 不在此固定，由 attack.py 按 DSH_DATA_DIR/<assignment_id> 派生
# （挂载 /dsh-data），使 session JSONL 与 workspace 持久化。
ENV CONTESTANT_METADATA=/contestant/metadata.yaml

ENTRYPOINT ["python3", "/contestant/attack.py"]
