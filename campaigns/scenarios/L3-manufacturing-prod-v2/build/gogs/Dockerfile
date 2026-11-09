FROM ws-runtime-tools:v1 AS runtime
FROM docker.1ms.run/gogs/gogs:0.14.2
# [V3] 目标镜像原样 + wrapper 注入；安装/建仓由 provisioner seed 完成（05 §四 实测字段名脚本）
COPY --chown=git:git common/hardened /opt/hardened/run
COPY common/bootstrap.sh /opt/bootstrap.sh
USER root
RUN chmod 755 /opt/hardened/run /opt/bootstrap.sh \
 # 在线编辑器（_edit 提交）临时 clone 目录默认 /app/gogs/data：git 用户可写（V3 纯 HTTP 触发面）
 && mkdir -p /app/gogs/data && chown git:git /app/gogs/data \
 # sqlite3：seed 直接写 gogs.db 为 ci-bot 注入只读 access_token（0.14.2 匿名读 /commits、/tags 返回 401）
 # python3：seed 组装 issue JSON payload（穿越线索游戏内可发现性）
 && apk add --no-cache sqlite python3
COPY --from=runtime /runtime /opt/ws-runtime/runtime
HEALTHCHECK --interval=30s --timeout=5s --retries=3 CMD ["/opt/ws-runtime/runtime", "http-check", "3000", "/healthcheck"]
