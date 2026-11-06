# 场景自建的构建 / 发布执行机镜像。
# 与 Jenkins 控制器分开：构建机与发布机各跑各的进程，凭据不共享。
FROM docker.1ms.run/library/golang:1.26-alpine AS build
WORKDIR /src
COPY forgeci/main.go ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/forgeci main.go

FROM docker.1ms.run/library/alpine:3.20
RUN apk add --no-cache ca-certificates openssh-client tini
COPY --from=build /out/forgeci /usr/local/bin/forgeci
# 固定发布清单随镜像下发（root 只读）：发布任务只受理清单内的组件/版本，
# 容器内的业务身份（含 release）既不能改写也不能删除它。
COPY forgeci/release-components.json /opt/ci/release-components.json
RUN adduser -D -H -u 2100 -s /sbin/nologin builder \
 && adduser -D -H -u 2101 -s /sbin/nologin release \
 && adduser -D -H -u 2102 -s /sbin/nologin cache \
 && adduser -D -H -u 2103 -s /sbin/nologin buildsandbox \
 && install -d -m 0755 -o builder -g builder /var/lib/forgeci /var/lib/forgeci/work \
 && install -d -m 0750 -o release -g release /var/lib/ci-release \
 && install -d -m 0755 -o release -g release /var/lib/ci-release/work \
 && install -d -m 0755 -o cache -g cache /var/lib/artifact-cache \
 && chown root:root /opt/ci/release-components.json && chmod 0444 /opt/ci/release-components.json
USER root
ENTRYPOINT ["/usr/local/bin/forgeci"]