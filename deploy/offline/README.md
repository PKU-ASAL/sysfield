# CyberField Offline Runtime

这是自包含的 Linux amd64 运行时发行包，不需要源码仓库。

## 首次安装

```sh
cp platform.env.example /etc/cyberfield/platform.env
# 编辑外部配置，至少填写主密钥、local 管理员密码、Sysbox/Grafana 密码
make install ENV_FILE=/etc/cyberfield/platform.env
```

`install` 会校验主机、校验全部文件、导入平台和赛题镜像、以 `--no-build --pull never` 启动平台，并发布包内官方 `test-*` 赛题。

## 日常操作

```sh
make up ENV_FILE=/etc/cyberfield/platform.env
make status ENV_FILE=/etc/cyberfield/platform.env
make health
make logs SERVICE=cyberfieldd ENV_FILE=/etc/cyberfield/platform.env
make down ENV_FILE=/etc/cyberfield/platform.env
```

`down` 保留 Docker volumes。`purge` 才会删除本 Compose 项目的数据库和监控数据。

赛题镜像也可以独立导入：

```sh
make load-platform
make load-scenarios
make publish API_URL=https://field.example.org
```

发布赛题需要管理员 session。设置 `COOKIE_FILE=/path/admin.cookies` 使用已有 cookie；local 认证也可以让 `publish` 交互式读取用户名和密码。密码不会写入包或日志。

包内不包含 `.env`、数据库、Docker volumes、`.cyberfield`、`.sysbox`、备份、缓存或模型密钥。
