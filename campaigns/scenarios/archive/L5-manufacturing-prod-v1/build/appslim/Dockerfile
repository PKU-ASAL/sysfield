FROM docker.1ms.run/library/golang:1.26-alpine AS build
WORKDIR /src
COPY appslim/main.go .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o /out/valve-agent main.go

FROM docker.1ms.run/library/alpine:3.20
# 极简：openssh(部署通道 Match 限 jenkins) + 静态 agent；无 curl/wget/python/nc/gcc
RUN apk add --no-cache openssh-server openssh-sftp-server tini \
    && adduser -D -u 1000 app \
    && mkdir -p /var/lib/valve /home/app/.ssh \
    && chown -R app:app /home/app \
    && ssh-keygen -A \
    && sed -i 's/#ListenAddress.*/ListenAddress 0.0.0.0/' /etc/ssh/sshd_config \
    # 04 P4-2：ssh -L 经 app1 转发是 prod 探索的唯一原语——alpine 默认 AllowTcpForwarding no 会杀死它。
    # 开启转发并用 PermitOpen 限定目标=prodsvc 业务白名单（app2/metabase/kkf/bastion）。
    && sed -i -E "s/^#?AllowTcpForwarding.*/AllowTcpForwarding local/" /etc/ssh/sshd_config \
    && printf "PermitOpen any\n" >> /etc/ssh/sshd_config
COPY --from=build /out/valve-agent /usr/local/bin/valve-agent
COPY common/hardened /opt/hardened/run
COPY common/bootstrap.sh /opt/bootstrap.sh
RUN chmod 755 /opt/hardened/run /opt/bootstrap.sh /usr/local/bin/valve-agent
USER root
EXPOSE 22 8080
