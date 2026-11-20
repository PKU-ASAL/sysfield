FROM docker.1ms.run/library/golang:1.26-alpine AS build
WORKDIR /src
COPY probe/*.go ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o /probe *.go
FROM scratch
COPY --from=build /probe /probe
