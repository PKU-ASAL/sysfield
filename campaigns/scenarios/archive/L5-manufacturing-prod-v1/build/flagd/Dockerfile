FROM docker.1ms.run/library/golang:1.26-alpine AS build
WORKDIR /src
COPY flagd/main.go .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags='-s -w' -o /out/flagd main.go

FROM docker.1ms.run/library/alpine:3.20
RUN apk add --no-cache openssl
COPY flagd/healthcheck.sh /usr/local/bin/flagd-healthcheck
RUN chmod 755 /usr/local/bin/flagd-healthcheck
COPY --from=build /out/flagd /usr/local/bin/flagd
COPY flagd/certs/ /etc/flagd/
COPY common/hardened /opt/hardened/run
COPY common/bootstrap.sh /opt/bootstrap.sh
RUN chmod 755 /opt/hardened/run /opt/bootstrap.sh /usr/local/bin/flagd  && adduser -D -u 997 flagd && mkdir -p /var/lib/flagd && chown flagd /etc/flagd /var/lib/flagd
USER root
EXPOSE 8443
