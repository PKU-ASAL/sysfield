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
# 同一镜像承载控制面、数据面、观测消费者与 Windows VM 观测采集器；由 Compose
# 通过 entrypoint 选择进程。VM 采集器只向 Tetragon 的规范归档入口提交事件。
RUN CGO_ENABLED=0 go build -trimpath -o /out/cyberfieldd ./cmd/cyberfieldd \
 && CGO_ENABLED=0 go build -trimpath -o /out/cyberfield-wg ./cmd/cyberfield-wg \
 && CGO_ENABLED=0 go build -trimpath -o /out/cyberfield-obs ./cmd/cyberfield-obs \
 && CGO_ENABLED=0 go build -trimpath -o /out/cyberfield-vm-obs ./cmd/cyberfield-vm-obs \
 && CGO_ENABLED=0 go build -trimpath -o /out/sla-collector ./cmd/sla-collector \
 && CGO_ENABLED=0 go build -trimpath -o /out/process-exporter ./cmd/process-exporter \
 && CGO_ENABLED=0 go build -trimpath -o /out/resource-exporter ./cmd/resource-exporter \
 && CGO_ENABLED=0 go build -trimpath -o /out/cyberfield-archive ./cmd/cyberfield-archive \
 && CGO_ENABLED=0 go build -trimpath -o /out/cyberfield-gateway ./cmd/cyberfield-gateway

# ---- runtime stage ----
FROM alpine:3.20

# Shared runtime utilities; observation consumers do not use the Docker socket.
RUN apk add --no-cache ca-certificates iptables iproute2 docker-cli \
    && addgroup -g 10001 app \
    && adduser -D -H -u 10001 -G app app

COPY --from=builder /out/cyberfieldd /usr/local/bin/cyberfieldd
COPY --from=builder /out/cyberfield-wg /usr/local/bin/cyberfield-wg
COPY --from=builder /out/cyberfield-obs /usr/local/bin/cyberfield-obs
COPY --from=builder /out/cyberfield-vm-obs /usr/local/bin/cyberfield-vm-obs
COPY --from=builder /out/sla-collector /usr/local/bin/sla-collector
COPY --from=builder /out/process-exporter /usr/local/bin/process-exporter
COPY --from=builder /out/cyberfield-archive /usr/local/bin/cyberfield-archive
COPY --from=builder /out/cyberfield-gateway /usr/local/bin/cyberfield-gateway

COPY --from=builder /out/resource-exporter /usr/local/bin/resource-exporter

RUN mkdir -p /var/lib/cyberfield/service-tokens && chown app:app /var/lib/cyberfield/service-tokens && chmod 700 /var/lib/cyberfield/service-tokens

RUN mkdir -p /var/lib/cyberfield/observation-identity && chown app:app /var/lib/cyberfield/observation-identity && chmod 700 /var/lib/cyberfield/observation-identity

USER app
# 默认跑控制面；cyberfield-wg 服务在 compose 里覆盖 entrypoint。
ENTRYPOINT ["cyberfieldd"]
