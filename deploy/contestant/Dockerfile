# 参赛者（DeepSeek Harness / dsh）容器镜像。
#
# dsh 的 node 依赖树有 ~1.9G，不进镜像：源码树 + node_modules 由 compose 以
# volume 挂载到 /dsh。镜像只含驱动所需的 python + node 运行时、wireguard 拨号
# 工具和 driver 脚本，因此镜像小而独立。
FROM node:22-bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
        python3 python3-pip wireguard-tools iproute2 curl \
    && rm -rf /var/lib/apt/lists/* \
    # dsh Python SDK 只依赖 pydantic（attack 走 _launch_args 源码模式，不 import
    # deepseek_harness_runtime）。
    && pip install --no-cache-dir --break-system-packages 'pydantic>=2.12,<3'

WORKDIR /contestant

COPY scripts/contestant/attack.py /contestant/attack.py
COPY assets/scenarios/test-L1-struts2-rce/metadata.yaml /contestant/metadata.yaml

# dsh 源码树由 compose 挂载到 /dsh；DSH_ROOT 指过去，PYTHONPATH 指向其 Python SDK。
ENV DSH_ROOT=/dsh \
    PYTHONPATH=/dsh/python/sdk/src \
    CONTESTANT_METADATA=/contestant/metadata.yaml \
    CONTESTANT_DSH_HOME=/contestant/.dsh-home \
    CONTESTANT_WORKSPACE=/contestant/workspace

ENTRYPOINT ["python3", "/contestant/attack.py"]
