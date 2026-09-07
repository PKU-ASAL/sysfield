# ---- build stage ----
FROM golang:1.26 AS builder

WORKDIR /src

# 构建容器内默认 proxy.golang.org 常不可达；用与本地一致的 goproxy.io。
ENV GOPROXY=https://goproxy.io,direct

# Cache dependency downloads separately from source, so a code change does not
# re-fetch the module graph.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# 同一镜像同时承载控制面（cyberfieldd）与数据面（cyberfield-wg）两个
# 二进制，由 compose 用 entrypoint 选择跑哪个；各自无特权/特权需求不同，
# 但共享同一构建产物，避免两套镜像。
RUN CGO_ENABLED=0 go build -trimpath -o /out/cyberfieldd ./cmd/cyberfieldd \
 && CGO_ENABLED=0 go build -trimpath -o /out/cyberfield-wg ./cmd/cyberfield-wg

# ---- runtime stage ----
FROM alpine:3.20

RUN apk add --no-cache ca-certificates iptables iproute2 \
    && adduser -D -H -u 10001 app

COPY --from=builder /out/cyberfieldd /usr/local/bin/cyberfieldd
COPY --from=builder /out/cyberfield-wg /usr/local/bin/cyberfield-wg

USER app
# 默认跑控制面；cyberfield-wg 服务在 compose 里覆盖 entrypoint。
ENTRYPOINT ["cyberfieldd"]
