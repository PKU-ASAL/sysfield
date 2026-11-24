---
title: Web 入口与审计
description: 独立域名、路由、唯一公开 origin、TLS、访问审计，以及前端的开发与发布。
---

# Web 入口与审计

入口由宿主 nginx 终止 TLS 并写访问审计。审计头由 API 和 gateway 共同说明调用者，见本页“Web 访问审计”。

## 独立域名与应用入口

本仓库只构建比赛产品。公开社区网站与 Benchmark 由 `sysevolve-project-page` 独立发布。比赛前端直接使用独立域名根路径，不提供旧 `/match` 地址或兼容跳转。

### 路由

| 路径 | 职责 |
| --- | --- |
| `/` | 比赛入口 |
| `/admin`、`/admin/...` | 管理工作区 |
| `/campaigns/...` | 参赛工作区 |
| `/auth/continue`、`/auth/activate` | 浏览器登录、比赛选择与队伍激活页面 |
| `/auth/...` | 服务端认证协议 |
| `/v1/...` | 比赛 API 与授权观测 |
| `/grafana/...` | 管理员观测视图 |
| `/assets/...` | 前端静态资源，缺失时返回 404 |

nginx 只对当前应用路由提供 SPA 页面；其他路径返回 404。旧域名和路径书签需主动更新。

### 唯一公开 origin

`SYSFIELD_AUTH_ORIGIN` 是浏览器实际访问的协议、域名与可选端口，两种认证模式均必填。不含路径、尾斜杠、查询或凭据。生产使用 HTTPS，本机开发允许 loopback HTTP。

```dotenv
SYSFIELD_AUTH_ORIGIN=https://match.example.org
SYSFIELD_WEB_HOST_ADDR=127.0.0.1
SYSFIELD_WEB_PORT=39888
```

示例域名必须替换为本实例实际域名。以下地址自动派生，不再单独配置：

- OIDC 回调：`https://match.example.org/auth/oauth/callback`。在身份提供方注册该地址；`OAUTH_CLIENT_ID` 使用实际注册值。
- Grafana：`https://match.example.org/grafana/`。
- `./sysfield health` 默认探测公开 origin；可显式指定 `--web-url` 进行本机诊断，此覆盖不改变认证来源。

删除旧部署文件中的 `SYSFIELD_PUBLIC_URL`、`OAUTH_REDIRECT_URL`、`GRAFANA_ROOT_URL`、`SYSFIELD_MATCH_WEB_IMAGE` 与 `PUBLIC_MATCH_ORIGIN`。它们不再参与配置。API 与网关共享 origin 校验；Grafana 上下文 cookie 的 Secure 属性和上游协议头由可信配置决定，不受客户端转发头影响。

### TLS 入口

[宿主 nginx 示例](../../deploy/nginx/competition.conf.example) 将真实域名的 HTTPS 请求转发到本机 `127.0.0.1:39888`。配置实际证书后再启用，仓库不会自动申请证书或修改 DNS。示例保留原始请求路径、上传大小和流式读取超时，不记录认证与下载查询参数。

### Web 访问审计

启用该示例后，入口宿主把 HTTPS `/auth/` 和 `/v1/` 请求写入 `/var/log/nginx/sysfield-audit.log`，每行一个 JSON 对象。一行由两方各出一半：只有入口看得到真实来源 IP，只有 API 知道调用者是谁，所以 API 在每个响应上用五个响应头说明调用者，入口把它们写进日志后向浏览器隐藏（`proxy_hide_header`）。

| 字段 | 来源 | 含义 |
| --- | --- | --- |
| `time`、`client_ip`、`method`、`status`、`duration_s` | 入口 | 时间、来源 IP、方法、状态码、耗时 |
| `kind` | `X-Sysfield-Audit-Kind` | `team`（队伍令牌或队伍会话）、`admin`、`service`（服务凭据）、`user`（其余用户） |
| `campaign_id`、`team_id`、`subject` | `-Campaign`、`-Team`、`-Subject` | 调用者的比赛、队伍和主体（管理员是用户 ID，服务是服务身份，队伍是队伍 ID） |
| `route` | `X-Sysfield-Audit-Route` | 匹配到的路由模板，如 `POST /v1/contestant/assignments/{assignment_id}/submissions` |

- **说明这些头的有两个进程**：API，以及处理观测读取的 `gateway`（`/v1/assignments/{assignment_id}/observations`、`/observations/stream`、`/observations/export`）。观测读取不经过 API，早先只有入口这一半，真实比赛里约三分之一的 `/v1` 行没有调用者、路由也只是粗粒度的 `api`（2026-11-24 弹性 E2E 的审计核对发现）；现在 `gateway` 在自己认证之后同样说明调用者，所以“谁读了谁的观测数据”可查。两个进程共用 `auditheaders` 包，头的内容与限制相同。
- 身份来自已通过认证的请求，被拒绝的调用（403）同样有身份，所以越权尝试可查。认证失败的 `/v1` 请求没有身份，路由只是 `/v1/`。队伍 Token 登录成功时，API 返回已验证的比赛和队伍，路由是 `POST /auth/team/join`。
- **不记录**路径参数的具体值、查询串、请求体、令牌和 flag：路由只有模板，日志用 `$uri` 而不是整行请求。静态资源不记。
- 这是网络层的访问证据；flag 提交、重置请求和环境事件等业务审计仍以数据库里追加式的记录为准，见[评分与审计](../concepts/scoring-and-audit.md)。
- 容器内 nginx 不是审计记录：它只写不含查询串的访问日志（时间、地址、方法、路径、状态、耗时）。nginx 默认的访问日志会把查询串一起写进容器日志，所以这里改成了不含查询串的格式。

查询示例：

```sh
LOG=/var/log/nginx/sysfield-audit.log
# 某支队伍的全部调用
sudo jq -c --arg team '队伍ID' 'select(.team_id == $team) | {time, client_ip, route, status}' $LOG
# 某支队伍提交 flag 的次数和来源
sudo jq -r --arg team '队伍ID' 'select(.team_id == $team and (.route | test("/submit|/submissions"))) | [.time, .client_ip, .status] | @tsv' $LOG
# 管理员的写操作
sudo jq -c 'select(.kind == "admin" and .method != "GET") | {time, client_ip, subject, route, status}' $LOG
# 被拒绝的调用
sudo jq -c 'select(.status == 401 or .status == 403) | {time, client_ip, kind, team_id, route, status}' $LOG
# 某支队伍的成功登录来源
sudo jq -c --arg team '队伍ID' 'select(.route == "POST /auth/team/join" and .status == 200 and .team_id == $team) | {time, client_ip}' $LOG
```

部署时同步更新 API、Web 镜像和实际承接公网流量的宿主 Nginx 配置，运行 `sudo nginx -t` 验证后再 reload。保持 Web 端口只绑定回环地址。若入口前有负载均衡，仅对已核实的代理网段配置 `set_real_ip_from` 和对应的 `real_ip_header`，否则 `client_ip` 将记录负载均衡地址。上线前以 `0640` 权限预建日志文件，限制读取人员，并确认宿主的 Nginx logrotate 规则覆盖此文件、轮转后重新打开日志，保留周期覆盖比赛和申诉期。

容器内 nginx 的 `server_name _` 是内部入口，不需要写死公网域名。域名匹配和证书属于外层 TLS 入口。认证、API、观测与比赛 UI 始终同源，不新增跨域 cookie 或 CORS。

Web 默认仅监听回环地址。远程入口代理需要把 `SYSFIELD_WEB_HOST_ADDR` 设置为受控私网地址，并限制到可信代理的连接；不要为此公开内部 API、网关或数据库端口。

### 开发与发布

默认发布产物是容器镜像。`make build ENV_FILE=/absolute/config/match.env` 构建当前实例启用服务中有 build 定义的镜像，不启动容器；`SERVICE=web` 可只构建 Web。外部 Sysbox、Tetragon 与第三方预构建镜像仍按部署配置单独准备，`make build` 不替代镜像准入或拉取流程。

`./sysfield deploy` 继续只构建并更新 api/gateway/web，`--service` 可缩小范围；`./sysfield up` 会构建并启动所选完整栈，`./sysfield restart` 仅重启现有进程。`make` 本身仍显示帮助，不会隐式部署。

本地调试或 CI 需要宿主制品时使用 `make build-binary`（全部 Go 命令输出到 `bin/`，可用 `BINARY_DIR` 更改）或 `make build-web`（输出到 `apps/match/dist`）。这些本地构建不读取实例配置；旧 `build-api` 入口移除。

```sh
make dev
make build-web
./sysfield deploy --service web --env-file /absolute/config/match.env
./sysfield status --env-file /absolute/config/match.env
./sysfield logs --service web --env-file /absolute/config/match.env
```

开发默认使用 `127.0.0.1:5173`，可通过 `DEV_HOST` 和 `MATCH_PORT` 修改。开发前端仍需后端，认证 origin 必须与浏览器实际开发入口匹配。

生产只有 `deploy/images/web.Dockerfile`、`SYSFIELD_WEB_IMAGE` 和主 Compose 入口。不再使用多应用 CLI、额外 match overlay 或另一套 Web 镜像变量。更新 Web 不改变实例 project、持久卷或数据库身份。完整实例准备见[部署指南](deploy.md)。

### 比赛 UI

比赛镜像直接构建 `apps/match/src` 内的基础组件与主题，不依赖共享包制品或相邻仓库。组件修改需进行前端回归。详见[前端指南](../development/frontend.md)。
