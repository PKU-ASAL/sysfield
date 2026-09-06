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
RUN CGO_ENABLED=0 go build -trimpath -o /out/cyberfieldd ./cmd/cyberfieldd

# ---- runtime stage ----
FROM alpine:3.20

RUN apk add --no-cache ca-certificates \
    && adduser -D -H -u 10001 app

COPY --from=builder /out/cyberfieldd /usr/local/bin/cyberfieldd

USER app
ENTRYPOINT ["cyberfieldd"]
