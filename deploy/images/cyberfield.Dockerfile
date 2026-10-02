# ---- build stage ----
FROM golang:1.26 AS builder

WORKDIR /src

# 构建容器内默认 proxy.golang.org 常不可达；用与本地一致的 goproxy.io。
ENV GOPROXY=https://goproxy.io,direct

# Cache dependency downloads separately from source, so a code change does not
# re-fetch the module graph.
COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY migrations/ ./migrations/
# 同一镜像同时承载控制面（cyberfieldd）、数据面（cyberfield-wg）、观测路由
# （cyberfield-obs）、SLA 采集（sla-collector）、进程存活（process-exporter）与
# agent 能力网关（cyberfield-gateway）六个二进制，由 compose 用 entrypoint 选择跑哪个。
RUN CGO_ENABLED=0 go build -trimpath -o /out/cyberfieldd ./cmd/cyberfieldd \
 && CGO_ENABLED=0 go build -trimpath -o /out/cyberfield-wg ./cmd/cyberfield-wg \
 && CGO_ENABLED=0 go build -trimpath -o /out/cyberfield-obs ./cmd/cyberfield-obs \
 && CGO_ENABLED=0 go build -trimpath -o /out/sla-collector ./cmd/sla-collector \
 && CGO_ENABLED=0 go build -trimpath -o /out/process-exporter ./cmd/process-exporter \
 && CGO_ENABLED=0 go build -trimpath -o /out/resource-exporter ./cmd/resource-exporter \
 && CGO_ENABLED=0 go build -trimpath -o /out/cyberfield-gateway ./cmd/cyberfield-gateway

# ---- runtime stage ----
FROM alpine:3.20

# docker-cli 供 cyberfield-obs 用（docker inspect 反查 label + docker exec tetragon 取事件流）。
RUN apk add --no-cache ca-certificates iptables iproute2 docker-cli \
    && adduser -D -H -u 10001 app

COPY --from=builder /out/cyberfieldd /usr/local/bin/cyberfieldd
COPY --from=builder /out/cyberfield-wg /usr/local/bin/cyberfield-wg
COPY --from=builder /out/cyberfield-obs /usr/local/bin/cyberfield-obs
COPY --from=builder /out/sla-collector /usr/local/bin/sla-collector
COPY --from=builder /out/process-exporter /usr/local/bin/process-exporter
COPY --from=builder /out/cyberfield-gateway /usr/local/bin/cyberfield-gateway

COPY --from=builder /out/resource-exporter /usr/local/bin/resource-exporter

# 观测链路取 tetragon 事件流的入口脚本：按 compose 标签解析 tetragon 容器，
# 而不是假定容器名（同一份栈可在不同项目名下运行）。
COPY deploy/scripts/tetragon-stream.sh /usr/local/bin/tetragon-stream.sh
RUN chmod +x /usr/local/bin/tetragon-stream.sh

RUN mkdir -p /var/lib/cyberfield/service-tokens && chown app:app /var/lib/cyberfield/service-tokens && chmod 700 /var/lib/cyberfield/service-tokens

RUN mkdir -p /var/lib/cyberfield/observation-identity && chown app:app /var/lib/cyberfield/observation-identity && chmod 700 /var/lib/cyberfield/observation-identity

USER app
# 默认跑控制面；cyberfield-wg 服务在 compose 里覆盖 entrypoint。
ENTRYPOINT ["cyberfieldd"]
