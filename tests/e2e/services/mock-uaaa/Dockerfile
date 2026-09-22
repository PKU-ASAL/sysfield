FROM golang:1.26 AS builder
WORKDIR /src
ENV GOPROXY=https://goproxy.io,direct
COPY go.mod go.sum ./
RUN go mod download
COPY tests/e2e/services/mock-uaaa ./tests/e2e/services/mock-uaaa
RUN CGO_ENABLED=0 go build -trimpath -o /out/mock-uaaa ./tests/e2e/services/mock-uaaa

FROM alpine:3.20
COPY --from=builder /out/mock-uaaa /usr/local/bin/mock-uaaa
ENTRYPOINT ["mock-uaaa"]
