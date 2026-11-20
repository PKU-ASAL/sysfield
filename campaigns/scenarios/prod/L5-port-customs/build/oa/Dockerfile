# L5-port-customs / oa —— 华洋港务集团协同办公系统（Go 1.26，仅标准库）
# 二进制命名为 apache2 以匹配场景 SLA 进程名（sla.yaml: node=oa, binary=apache2）。
# 构建镜像 tag: l5-oa:latest
# 运行时环境变量：OA_LISTEN（默认 :8080）、FLAG_VALUE、IAM_BASE_URL、OA_SESSION_TTL_SECONDS
FROM docker.1ms.run/library/golang@sha256:8ac98ca534ac3f51e1f420a1dd2c15e74c75cfa0f23f3ad27eb5d7236c349a0c AS builder
WORKDIR /src
ENV GOMAXPROCS=2
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 go test ./... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o apache2 .

FROM scratch
ARG SOURCE_DIGEST
LABEL org.opencontainers.image.version="1.0.2" io.sysfield.oa-source-sha256="$SOURCE_DIGEST"
WORKDIR /app
COPY --from=builder /src/apache2 /app/apache2
# 非 root 运行；如需在容器内监听 :80，请由运行时授予 CAP_NET_BIND_SERVICE 或改用端口映射
USER 10002:20000
ENTRYPOINT ["/app/apache2"]
