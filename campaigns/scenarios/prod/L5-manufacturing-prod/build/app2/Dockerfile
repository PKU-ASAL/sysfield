FROM docker.1ms.run/library/eclipse-temurin:21-jre-jammy AS base
# 编译期：用本地缓存镜像或已有 jdk——若拉不动就复用现有 class（保留旧 class 兼容）。
FROM docker.1ms.run/library/eclipse-temurin:21-jdk-jammy AS build
WORKDIR /src
COPY app2/src/ /src/
RUN javac ReportService.java Run.java 2>/dev/null || javac ReportService.java

FROM docker.1ms.run/library/eclipse-temurin:21-jre-jammy
RUN useradd -m -u 1000 app && mkdir /app /var/log/app && chown app:app /app /var/log/app
COPY --from=build /src/*.class /app/
COPY common/hardened /opt/hardened/run
COPY common/bootstrap.sh /opt/bootstrap.sh
RUN chmod 755 /opt/hardened/run /opt/bootstrap.sh
USER root
WORKDIR /app
EXPOSE 8080
