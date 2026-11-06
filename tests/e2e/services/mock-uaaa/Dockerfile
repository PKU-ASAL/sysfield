FROM golang:1.26 AS builder
WORKDIR /src
ENV GOPROXY=https://goproxy.io,direct
# The mock is its own module: the workspace root is dependency-free and does
# not carry a go.sum, so the build must use the module next to main.go.
COPY tests/e2e/services/mock-uaaa/go.mod tests/e2e/services/mock-uaaa/go.sum ./
RUN go mod download
COPY tests/e2e/services/mock-uaaa/main.go ./
RUN CGO_ENABLED=0 go build -trimpath -o /out/mock-uaaa .

FROM alpine:3.20
COPY --from=builder /out/mock-uaaa /usr/local/bin/mock-uaaa
ENTRYPOINT ["mock-uaaa"]
