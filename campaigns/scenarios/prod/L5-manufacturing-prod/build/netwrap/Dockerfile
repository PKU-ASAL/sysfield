ARG BASE_IMAGE
FROM ws-runtime-tools:v1 AS runtime
FROM ws-nettools:v1 AS nettools
FROM ${BASE_IMAGE}
ARG BASE_IMAGE
USER root
COPY --from=runtime /runtime /opt/ws-runtime/runtime
COPY --from=nettools /out/ /opt/ws-net/
COPY common/hardened /opt/hardened/run
# 只注入运行所需脚本；Dockerfile 自身不入镜像（暴露构建上下文与内部镜像名）
COPY netwrap/network.sh netwrap/services.sh netwrap/ipv6.sh netwrap/honeypot-egress.sh netwrap/mysql-entrypoint.sh netwrap/router-start.sh netwrap/deploy_key netwrap/deploy_key.pub /opt/ws-init/
RUN chmod 755 /opt/hardened/run /opt/ws-init/*.sh && \
    if [ -f /usr/local/bin/docker-entrypoint.sh ] && [ -d /var/lib/mysql ]; then \
      mv /usr/local/bin/docker-entrypoint.sh /usr/local/bin/ws-native-entrypoint.sh; \
      cp /opt/ws-init/mysql-entrypoint.sh /usr/local/bin/docker-entrypoint.sh; \
    fi && \
    if [ -f /usr/lib/frr/docker-start ]; then \
      mv /usr/lib/frr/docker-start /usr/lib/frr/ws-native-start; \
      cp /opt/ws-init/router-start.sh /usr/lib/frr/docker-start; \
    fi

# 部署密钥只保留在真正用得到它的基础镜像里。按镜像内已有的可执行文件判断，
# 不依赖镜像 tag 的拼写（tag 会随轮次改名）。
RUN if [ ! -x /usr/local/bin/forgeci ]; then rm -f /opt/ws-init/deploy_key; fi; \
    if [ ! -x /usr/local/bin/forgeci ] && [ ! -x /usr/local/bin/deployctl ]; then rm -f /opt/ws-init/deploy_key.pub; fi
