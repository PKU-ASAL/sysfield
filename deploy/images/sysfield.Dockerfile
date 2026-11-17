# ---- build stage ----
FROM golang:1.26 AS builder

WORKDIR /src

# 构建容器内默认 proxy.golang.org 常不可达；用与本地一致的 goproxy.io。
ENV GOPROXY=https://goproxy.io,direct

# Cache dependency downloads separately from source, so a code change does not
# re-fetch the module graph.
COPY services/match/go.mod services/match/go.sum ./
RUN go mod download

COPY services/match/cmd/ ./cmd/
COPY services/match/internal/ ./internal/
COPY services/match/migrations/ ./migrations/
# 同一镜像同时承载控制面（sysfield-match）、数据面（sysfield-access）、观测路由
# （sysfield-observation-consumer）、SLA 采集（sla-collector）、进程存活（process-exporter）与
# agent 能力网关（sysfield-gateway）等二进制，以及 worker 宿主上的只读归档服务
# （sysfield-observation-reader），由 compose 用 entrypoint 选择跑哪个。
RUN CGO_ENABLED=0 go build -trimpath -o /out/sysfield-match ./cmd/sysfield-match \
 && CGO_ENABLED=0 go build -trimpath -o /out/sysfield-access ./cmd/sysfield-access \
 && CGO_ENABLED=0 go build -trimpath -o /out/sysfield-observation-consumer ./cmd/sysfield-observation-consumer \
 && CGO_ENABLED=0 go build -trimpath -o /out/sla-collector ./cmd/sla-collector \
 && CGO_ENABLED=0 go build -trimpath -o /out/process-exporter ./cmd/process-exporter \
 && CGO_ENABLED=0 go build -trimpath -o /out/resource-exporter ./cmd/resource-exporter \
 && CGO_ENABLED=0 go build -trimpath -o /out/sysfield-archive-worker ./cmd/sysfield-archive-worker \
 && CGO_ENABLED=0 go build -trimpath -o /out/sysfield-gateway ./cmd/sysfield-gateway \
 && CGO_ENABLED=0 go build -trimpath -o /out/sysfield-observation-reader ./cmd/sysfield-observation-reader

# ---- runtime stage ----
FROM alpine:3.20

# Shared runtime utilities; observation consumers do not use the Docker socket.
RUN apk add --no-cache ca-certificates iptables iproute2 docker-cli \
    && addgroup -g 10001 app \
    && adduser -D -H -u 10001 -G app app

COPY --from=builder /out/sysfield-match /usr/local/bin/sysfield-match
COPY --from=builder /out/sysfield-access /usr/local/bin/sysfield-access
COPY --from=builder /out/sysfield-observation-consumer /usr/local/bin/sysfield-observation-consumer
COPY --from=builder /out/sla-collector /usr/local/bin/sla-collector
COPY --from=builder /out/process-exporter /usr/local/bin/process-exporter
COPY --from=builder /out/sysfield-archive-worker /usr/local/bin/sysfield-archive-worker
COPY --from=builder /out/sysfield-gateway /usr/local/bin/sysfield-gateway
COPY --from=builder /out/sysfield-observation-reader /usr/local/bin/sysfield-observation-reader

COPY --from=builder /out/resource-exporter /usr/local/bin/resource-exporter

RUN mkdir -p /var/lib/sysfield/service-tokens && chown app:app /var/lib/sysfield/service-tokens && chmod 700 /var/lib/sysfield/service-tokens

RUN mkdir -p /var/lib/sysfield/observation-identity && chown app:app /var/lib/sysfield/observation-identity && chmod 700 /var/lib/sysfield/observation-identity

USER app
# 默认跑控制面；sysfield-access 服务在 compose 里覆盖 entrypoint。
ENTRYPOINT ["sysfield-match"]
