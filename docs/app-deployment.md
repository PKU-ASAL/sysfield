# 应用独立部署与组合部署

website、benchmark、match 支持独立构建和组合启动。公开应用部署不需要比赛数据库、Sysbox 或比赛密钥；match 的生产部署复用既有比赛实例，仍需完成[部署准备](../deploy/README.md)。

## 开发与构建

在仓库根目录执行，依赖要求见[贡献指南](../CONTRIBUTING.md)：

```sh
make dev-website
make dev-benchmark
make dev-match
make dev APPS="website benchmark match"
make build-apps APPS="website benchmark match"
```

`APPS` 默认是 `website`，也可选择任意非空组合。未知名称会在执行外部命令前报错。开发端口分别为 `4321`、`4322`、`5173`，可用 `WEBSITE_PORT`、`BENCHMARK_PORT`、`MATCH_PORT` 覆盖。默认监听 `127.0.0.1`；需要远程预览时显式设置 `DEV_HOST`。端口冲突直接报错，不自动改端口。组合开发中任一服务退出会停止本次启动的其他服务，Ctrl+C 同样清理本次进程。

开发模式会生成对应本地端口的公共链接；未选择独立 benchmark 时，评测链接继续使用 website 的嵌入页面。未启动的比赛应用链接不会自动启动服务。可通过进程环境 `PUBLIC_WEBSITE_ORIGIN`、`PUBLIC_BENCHMARK_ORIGIN`、`PUBLIC_MATCH_ORIGIN` 覆盖链接地址。`DEV_HOST=0.0.0.0` 仅控制监听；远程访问时应显式提供浏览器可达的这三个 origin。

`dev-match` 只启动比赛前端，其认证和 API 仍需已配置的后端。benchmark 开发入口是 `/benchmark/`，英文是 `/en/benchmark/`；原 `?lang=en` 预览方式仍可用。

## 服务器 A：公开应用

复制公开配置到仓库外的部署目录，编辑公开地址和监听端口：

```sh
cp deploy/public.env.example /absolute/config/public.env
make deploy-apps APPS="website benchmark" PUBLIC_ENV=/absolute/config/public.env
make status-apps APPS="website benchmark" PUBLIC_ENV=/absolute/config/public.env
make logs-apps APPS="website benchmark" PUBLIC_ENV=/absolute/config/public.env
```

默认 Compose project 是 `sysfield-public`，用 `PUBLIC_PROJECT` 覆盖。每次操作须使用相同的 project 和配置文件。未设置 `PUBLIC_ENV` 时使用默认公开设置，不读取根 `.env`。环境变量仍可覆盖 Compose 配置。公开 project 必须与比赛 project 不同。

两个独立镜像由 `deploy/images/apps.Dockerfile` 的 `website`、`benchmark` target 构建；默认分别监听本机 `8080`、`8081`，均使用 `/healthz` 静态健康检查。`deploy-apps` 构建后在后台启动并等待所选应用健康，容器使用 `unless-stopped` 重启策略。构建只执行对应前端的 build 脚本，工作区依赖安装仍使用统一锁文件。

`website` 仍包含嵌入式 `/benchmark/` 页面，保证现有单站部署可用；选择独立 benchmark 后应由入口明确把评测路径交给该服务。独立 benchmark 拥有公共导航、语言与主题控件，展示组件仍复用 `packages/benchmark/view`。它不读取私有比赛数据。

## 服务器 B：比赛平台

先按现行部署指南配置 `.env`、持久目录、Sysbox 身份、网络与观测；新入口不代替这些准备：

```sh
make deploy-apps APPS="match" ENV_FILE=/absolute/config/match.env
make status-apps APPS="match" ENV_FILE=/absolute/config/match.env
make logs-apps APPS="match" ENV_FILE=/absolute/config/match.env
```

此处 `match` 表示完整比赛栈，部署沿用 `deploy/compose.yaml` 和原实例身份，再叠加 `deploy/match.compose.yaml`。只替换原 `web` 服务的镜像构建目标，保留网络、卷、端口、依赖和 `/ready` 检查，不另建控制器或数据库。`status-apps`、`logs-apps` 查看比赛 Web 入口；后端状态和日志继续使用原 `make status`、`make logs SERVICE=api`。

同机也可选择 `APPS="website benchmark match"`，公开应用与比赛实例仍属不同 Compose project，端口应互不冲突。所有所选 Compose 配置先校验，再执行部署；跨 project 部署并非原子操作，后一步失败不回滚前一步。

既有 `make up`、`make deploy` 和合并 `web` 镜像继续可用。切回旧入口会重新构建合并站点镜像，属于明确的部署切换，不应混用两套入口进行日常更新。

## 独立域名

在公开配置中设置完整 origin，不包含路径、查询参数或凭据：

```dotenv
PUBLIC_WEBSITE_ORIGIN=https://www.example.com
PUBLIC_BENCHMARK_ORIGIN=https://benchmark.example.com
PUBLIC_MATCH_ORIGIN=https://match.example.com
```

主站为根路径；benchmark 域名根路径重定向到 `/benchmark/`，match 域名根路径重定向到 `/match/`。英文评测仍在 `/en/benchmark/`。公共地址在构建时注入，因此更改 origin 后需重新部署相关公开镜像；它们不是客户端 API 地址。

[独立域名入口示例](../deploy/nginx/ingress-domains.conf.example)可由部署者配置 TLS 证书、域名和服务器 B 的私网地址后使用，也可把比赛域名入口直接放在服务器 B。示例是反向代理配置，不自动申请证书或修改 DNS。

比赛平台的 `SYSFIELD_AUTH_ORIGIN`、`SYSFIELD_PUBLIC_URL` 和 OIDC 回调必须对应比赛的浏览器实际 origin。cookie 的 Secure 和 CSRF 校验由受信任的认证配置决定，不通过公共主站共享 session。

## 统一域名分路径

三个 `PUBLIC_*_ORIGIN` 留空，公共链接使用同源路径。使用[分路径入口示例](../deploy/nginx/ingress-paths.conf.example)，配置 TLS 与上游地址：

| 路径 | 服务 |
| --- | --- |
| `/`、`/_astro/`、公开内容 | website |
| `/benchmark/`、`/en/benchmark/`、`/benchmark/assets/` | benchmark |
| `/match/`、`/auth/`、`/v1/`、`/grafana/`、旧比赛跳转 | match 入口 |
| `/health`、`/ready` | match 入口 |

入口保留原路径和查询参数。比赛前端、认证、API、观测网关始终同源；不能只转发 `/match/`，也不需要放宽 CORS 或跨域 cookie。上传限制和流式导出超时在示例中保留。外层入口不记录认证查询参数，比赛内部代理继续使用规范路由表。

配置中的内部端口只对入口代理可达；跨服务器流量使用可信私网或经认证的传输通道。TLS、证书与可信代理链由部署环境负责。现有比赛 nginx 向内部服务设置自身连接协议；认证与外部回调必须使用上述显式公开 origin，不能依靠任意客户端的转发头推断。

## 停止和健康边界

```sh
make stop-apps APPS="website benchmark" PUBLIC_ENV=/absolute/config/public.env
make stop-apps APPS="match" ENV_FILE=/absolute/config/match.env
```

停止只作用于所选入口；match 只停止 `web`，数据库、控制器、运行环境与观测服务仍运行。停止不是比赛归档，也不删除数据或回收赛题资源。需要全栈停止时使用既有 `make down ENV_FILE=...`。

静态健康检查只证明静态入口可用。比赛 `/ready` 也不能代替真实环境、WireGuard 和 Tetragon 的完整验收。
