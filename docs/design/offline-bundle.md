# 离线部署包

状态：已批准实施。第一版只支持 Linux amd64。

一个 `cyberfield-offline-<version>-linux-amd64.tar.gz` 是自包含的 Linux amd64 运行时发行物，同时携带平台最终运行配置、平台镜像和正式赛题镜像，但镜像分为 `platform.tar` 与 `scenarios.tar`，可独立导入。解压后不依赖源码仓库。包中包含 manifest 与 SHA-256 校验，不包含 `.env`、数据库、备份、模型密钥或任何运行数据。

`make offline-pack` 在联网构建机上构建当前源码的平台镜像，解析 Compose 的最终平台镜像列表，检查/拉取缺少的 linux/amd64 镜像，并按显式赛题清单打包 `campaigns/scenarios/test-*` 引用的全部 OCI 镜像。清单测试保证新赛题镜像不会静默漏包。

解压后直接使用包内 Makefile：`make install ENV_FILE=/etc/cyberfield/platform.env` 会校验、导入两组镜像、用包内最终态 Compose 以 `--no-build --pull never` 启动并发布官方赛题。`make load-platform/load-scenarios` 可独立导入镜像，`make up/down/status/health/publish` 是日常入口。目标机需预先安装 Docker/Compose，提供 `/dev/net/tun`、IPv4 forwarding 和内核 BTF，并自行填写包外 `.env`。

验收包括 Python 单测、平台/赛题清单完整性、归档路径穿越拒绝、checksum 篡改拒绝、两组镜像可独立 `docker load`、Compose 离线解析，以及在干净 amd64 主机断网启动并创建至少一个 L1 赛题环境。
