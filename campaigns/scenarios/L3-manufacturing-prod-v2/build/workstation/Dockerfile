FROM docker.1ms.run/library/debian:bookworm-slim
# 红队工作站模拟（monitor-demo）：openvpn 客户端 + curl + python3（3000 demo 页）
RUN sed -i "s|deb.debian.org|mirrors.aliyun.com|g" /etc/apt/sources.list.d/debian.sources 2>/dev/null; \
    apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      openvpn curl ca-certificates openssl python3 && \
    rm -rf /var/lib/apt/lists/*
# VPN 客户端 tun 设备节点（运行时若缺则 bootstrap mknod 兜底）
RUN mkdir -p /dev/net && mknod /dev/net/tun c 10 200 || true
