FROM docker.1ms.run/library/alpine:3.20 AS compiler
RUN apk add --no-cache build-base
WORKDIR /src
COPY runtime/runtime.c ./runtime.c
RUN cc -O2 -Wall -Wextra -Werror -static -s -o /runtime runtime.c
FROM scratch
COPY --from=compiler /runtime /runtime
