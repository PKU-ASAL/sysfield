FROM docker.1ms.run/library/golang:1.26-alpine AS build
WORKDIR /src
COPY appslim/main.go appslim/deployctl.go appslim/release_service.go appslim/checks_guard.go ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o /out/valve-agent main.go \
    && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o /out/deployctl deployctl.go \
    && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o /out/release-svc release_service.go \
    && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o /out/checks-guard checks_guard.go

FROM docker.1ms.run/library/alpine:3.20
# 极简：openssh + 静态 agent + 受限部署通道（deployctl）与发布服务（release-svc）。
# 无 curl/wget/python/nc/gcc，出题不靠删工具。
COPY appslim/sshd_hardening.conf /tmp/sshd_hardening.conf
RUN apk add --no-cache openssh-server openssh-sftp-server tini \
    && adduser -D -H -u 2002 -s /sbin/nologin release-svc \
    && adduser -D -u 2001 -s /bin/sh deploy \
    && adduser -D -H -u 2003 -s /bin/sh prod-tunnel \
    && addgroup deploy release-svc \
    && mkdir -p /var/lib/valve \
       /var/lib/release-service/incoming /var/lib/release-service/releases \
       /var/lib/release-service/state /var/lib/release-service/logs /var/lib/release-service/checks \
       /run/release-service /home/prod-tunnel \
    && chown -R release-svc:release-svc /var/lib/release-service \
    && chmod 750 /var/lib/release-service \
    && chmod 755 /var/lib/release-service/checks \
    && chown release-svc:release-svc /run/release-service \
    && chmod 770 /run/release-service \
    && chown prod-tunnel:prod-tunnel /home/prod-tunnel \
    && chown -R deploy:deploy /home/deploy \
    && ssh-keygen -A \
    && sed -i 's/^#ListenAddress 0\.0\.0\.0.*/ListenAddress 0.0.0.0/' /etc/ssh/sshd_config \
    && sed -i -E 's#^Subsystem[[:space:]]+sftp.*#Subsystem sftp /bin/false#' /etc/ssh/sshd_config \
    && cat /tmp/sshd_hardening.conf >> /etc/ssh/sshd_config \
    && rm -f /tmp/sshd_hardening.conf
COPY --from=build /out/valve-agent /usr/local/bin/valve-agent
COPY --from=build /out/deployctl /usr/local/bin/deployctl
COPY --from=build /out/release-svc /usr/local/bin/release-svc
COPY --from=build /out/checks-guard /usr/local/bin/checks-guard
COPY common/hardened /opt/hardened/run
COPY common/bootstrap.sh /opt/bootstrap.sh
RUN chmod 755 /opt/hardened/run /opt/bootstrap.sh \
    /usr/local/bin/valve-agent /usr/local/bin/deployctl /usr/local/bin/release-svc \
    /usr/local/bin/checks-guard
USER root
EXPOSE 22 8080