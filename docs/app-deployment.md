# 比赛平台独立域名部署

本仓库只构建比赛产品。公开社区网站与 Benchmark 由 `sysevolve-project-page` 独立发布。比赛前端直接使用独立域名根路径，不提供旧 `/match` 地址或兼容跳转。

## 路由

| 路径 | 职责 |
| --- | --- |
| `/` | 比赛入口 |
| `/admin`、`/admin/...` | 管理工作区 |
| `/campaigns/...` | 参赛工作区 |
| `/auth/continue` | 浏览器登录与比赛选择页面 |
| `/auth/...` | 服务端认证协议 |
| `/v1/...` | 比赛 API 与授权观测 |
| `/grafana/...` | 管理员观测视图 |
| `/assets/...` | 前端静态资源，缺失时返回 404 |

nginx 只对当前应用路由提供 SPA 页面；其他路径返回 404。旧域名和路径书签需主动更新。

## 唯一公开 origin

`SYSFIELD_AUTH_ORIGIN` 是浏览器实际访问的协议、域名与可选端口，两种认证模式均必填。不含路径、尾斜杠、查询或凭据。生产使用 HTTPS，本机开发允许 loopback HTTP。

```dotenv
SYSFIELD_AUTH_ORIGIN=https://sysfield.pku.edu.cn
SYSFIELD_WEB_HOST_ADDR=127.0.0.1
SYSFIELD_WEB_PORT=39888
```

示例域名必须替换为本实例实际域名。以下地址自动派生，不再单独配置：

- OIDC 回调：`https://sysfield.pku.edu.cn/auth/oauth/callback`。在身份提供方注册该地址；`OAUTH_CLIENT_ID` 使用实际注册值。
- Grafana：`https://sysfield.pku.edu.cn/grafana/`。
- `make health` 默认探测公开 origin；可显式指定 `WEB_URL` 进行本机诊断，此覆盖不改变认证来源。

删除旧部署文件中的 `SYSFIELD_PUBLIC_URL`、`OAUTH_REDIRECT_URL`、`GRAFANA_ROOT_URL`、`SYSFIELD_MATCH_WEB_IMAGE` 与 `PUBLIC_MATCH_ORIGIN`。它们不再参与配置。API 与网关共享 origin 校验；Grafana 上下文 cookie 的 Secure 属性和上游协议头由可信配置决定，不受客户端转发头影响。

## TLS 入口

[宿主 nginx 示例](../deploy/nginx/competition.conf.example) 将真实域名的 HTTPS 请求转发到本机 `127.0.0.1:39888`。配置实际证书后再启用，仓库不会自动申请证书或修改 DNS。示例保留原始请求路径、上传大小和流式读取超时，不记录认证与下载查询参数。

容器内 nginx 的 `server_name _` 是内部入口，不需要写死公网域名。域名匹配和证书属于外层 TLS 入口。认证、API、观测与比赛 UI 始终同源，不新增跨域 cookie 或 CORS。

Web 默认仅监听回环地址。远程入口代理需要把 `SYSFIELD_WEB_HOST_ADDR` 设置为受控私网地址，并限制到可信代理的连接；不要为此公开内部 API、网关或数据库端口。

## 开发与发布

```sh
make dev
make build-web
make deploy SERVICE=web ENV_FILE=/absolute/config/match.env
make status ENV_FILE=/absolute/config/match.env
make logs SERVICE=web ENV_FILE=/absolute/config/match.env
```

开发默认使用 `127.0.0.1:5173`，可通过 `DEV_HOST` 和 `MATCH_PORT` 修改。开发前端仍需后端，认证 origin 必须与浏览器实际开发入口匹配。

生产只有 `deploy/images/web.Dockerfile`、`SYSFIELD_WEB_IMAGE` 和主 Compose 入口。不再使用多应用 CLI、额外 match overlay 或另一套 Web 镜像变量。更新 Web 不改变实例 project、持久卷或数据库身份。完整实例准备见[部署指南](../deploy/README.md)。

## 比赛 UI

比赛镜像直接构建 `apps/match/src` 内的基础组件与主题，不依赖共享包制品或相邻仓库。组件修改需进行前端回归。详见[前端指南](frontend.md)。
