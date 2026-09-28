# CyberField Offline Runtime

这是自包含的 Linux amd64 运行时发行包，不需要源码仓库。平台镜像、Sysbox API
镜像和官方赛题镜像都已包含在包内；目标机不需要访问镜像仓库。

## 首次安装

```sh
cp platform.env.example platform.env
chmod 600 platform.env
# 编辑 platform.env，填写下面列出的必填变量
make install
```

`install` 会校验主机和包内 checksum，导入平台和赛题镜像，以
`--no-build --pull never` 启动平台，并发布包内官方 `test-*` 赛题。

`make up`、`make status` 等命令默认读取当前目录的 `platform.env`，也可以显式指定
`ENV_FILE=/path/to/platform.env`。

当前离线包使用固定的 Compose project `cyberfield`。请在一台 Docker 主机上只运行
一套该离线平台，不要为同一包传入其他 `PROJECT` 值，也不要并行安装第二套实例；
否则 Docker 可能提示 `cyberfield_default` 网络由另一个 project 创建。未来版本会
移除这个固定 project 限制，支持多实例并行运行。

## 必填配置

本地离线部署默认使用 `local` 认证，不需要 UAAA/OIDC。必须填写：

```dotenv
CYBERFIELD_MASTER_KEY=<至少 32 字节随机密钥>
CYBERFIELD_AUTH_MODE=local
CYBERFIELD_AUTH_ORIGIN=http://127.0.0.1:39888
LOCAL_ADMIN_USERNAME=admin
LOCAL_ADMIN_PASSWORD=<至少 16 字节密码>
SYSBOX_IMAGE=ghcr.io/pku-asal/sysbox:v0.3.2
SYSBOX_POSTGRES_PASSWORD=<随机密码>
CYBERFIELD_WG_ENDPOINT=127.0.0.1:39820
CYBERFIELD_WG_PRIVATE_KEY=<64 位十六进制私钥>
CYBERFIELD_WG_CONTROL_TOKEN=<独立生成的至少 32 字符控制口凭据，不能与主密钥共用>
```

如果启用 Grafana 管理界面，再填写：

```dotenv
GRAFANA_ADMIN_PASSWORD=<随机密码>
```

`SYSBOX_API_IMAGE` 不需要在目标机填写。Sysbox API 镜像会在导出时固定并随
`images/platform.tar` 一起导出。`OAUTH_*` 在 `local` 模式保持为空即可。

生成随机值示例：

```sh
openssl rand -hex 32
```

`make verify` 会在启动前检查配置文件和这些必填变量。首次启动成功后，可以从
`platform.env` 删除 `LOCAL_ADMIN_PASSWORD`；密码哈希已保存到 PostgreSQL。

## 日常操作

```sh
make up
make status
make health
make logs SERVICE=cyberfieldd
make down
```

`down` 保留 Docker volumes。`purge` 才会删除本 Compose 项目的数据库和监控数据。
日常命令不需要传 `PROJECT`；保持默认值 `cyberfield` 即可。

赛题镜像也可以独立导入：

```sh
make load-platform
make load-scenarios
make publish API_URL=http://127.0.0.1:39880
```

发布赛题需要管理员 session。设置 `COOKIE_FILE=/path/admin.cookies` 使用已有 cookie；
local 认证也可以让 `publish` 交互式读取用户名和密码。密码不会写入包或日志。

## 主机要求

目标机需要：

- Linux amd64；
- Docker Engine 和 Docker Compose plugin；
- `/dev/net/tun`；
- `net.ipv4.ip_forward=1`；
- `/sys/kernel/btf/vmlinux`；
- 能够运行 Sysbox 所需的 Docker、网络和特权能力。

包内不包含构建机 `.env`、数据库、Docker volumes、`.cyberfield`、`.sysbox`、备份、缓存或模型密钥。
