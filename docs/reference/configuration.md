---
title: 配置参考
description: 实例配置项、profile、默认值与当前组件名称。
---

# 配置参考

配置写在实例的私有环境文件里，`.env.example` 是带注释的模板。

## 配置实例

在仓库根执行：

```sh
cp .env.example .env
chmod 600 .env
```

编辑 `.env`，至少核对：实例身份与数据根、HMAC 主密钥、两个数据库、Sysbox 地址及镜像、WireGuard 身份/控制凭据/公开端点、唯一公开 origin、认证模式和管理员初始化参数、观测盘卷标及可观测服务密码。不要将填写后的文件提交到仓库。

| 设置 | 规则 |
| --- | --- |
| `COMPOSE_PROJECT_NAME` | 新实例示例为 `sysfield-match`；已有实例保留原值 |
| `SYSFIELD_DATA_DIR` | 归属明确的持久绝对路径，不能指向另一实例 |
| `SYSFIELD_WEB_PORT` | Web 入口端口，默认 `39888` |
| `SYSFIELD_AUTH_MODE` | `local` 本地认证或 `oidc` 身份提供方登录 |
| `SYSFIELD_LOCAL_REGISTRATION_ENABLED` | `false`（默认）或 `true`，控制普通用户名/密码自助注册；关闭时包括持平台注册邀请码注册，已有登录和队伍激活不受影响 |
| `SYSFIELD_AUTH_ORIGIN` | 唯一浏览器公开来源，两种认证模式均必填 |
| `SYSBOX_IMAGE` | API/agent 共用的已验证镜像，部署时固定版本 |
| `SYSFIELD_WG_ENDPOINT` | 参赛者可达的 WireGuard 地址和端口 |
| `PROFILES` | 空格分隔，默认 `access observe`；显式空值只启用基础服务 |
| `access` | 接入数据面与本地 Sysbox agent |
| `observe` | Tetragon、归档消费者及观测相关组件 |
| `archive` | 可选本地压缩 worker，不上传或删除原始证据 |
| `test` | 仅用于一次性数据库测试，不用于生产部署 |

首次部署还必须填写主密钥、WireGuard 私钥及控制凭据、数据库和 Grafana 密码；这些不由示例中的默认值代替。已有实例必须保留原 project、数据根与持久身份。`SYSFIELD_MASTER_KEY` 也用来派生 gateway 的游标签名密钥（观测导出和翻页游标）：它缺失或短于 32 字节时 gateway 拒绝启动；轮换它会让所有在途游标失效，检测服务等消费者收到 `410 cursor_expired` 后从头重读。同一个主密钥还派生每个 Assignment 的 flag canary、Apply 输入和 `verify-flag` 的校验，所以**比赛期间不要轮换它**（登记在数据库里的 worker 令牌也用它加密，轮换会使这些密文失效，需要重新登记）：已发放的 flag 将无法再通过校验。

**本地认证：**设置 `SYSFIELD_AUTH_MODE=local`、匹配访问地址的 `SYSFIELD_AUTH_ORIGIN`，填写 `LOCAL_ADMIN_USERNAME` 和至少 16 字节的强密码 `LOCAL_ADMIN_PASSWORD`，并清空 `OAUTH_CLIENT_ID`。管理员初始化后可从部署环境移除初始密码，重启不会重置数据库中的账号。

**自助注册配置：**默认关闭。在实例 `.env` 中显式设置 `SYSFIELD_LOCAL_REGISTRATION_ENABLED=true` 可开启，设为 `false` 则关闭，通过 `make deploy SERVICE=api` 更新并重新创建 API 容器。仅重启进程不会加载 Compose 中变更的环境变量。无需为了切换该值重建 Web；首次发布应包含后端准入和前端入口改动，可以先更新后端、再更新前端，不要求同时切换。旧前端不会读取开关，后端关闭后仍会显示注册入口，直到用户提交才收到拒绝。前端从 `/auth/session` 读取开关，隐藏注册按钮并显示关闭提示，后端同时拒绝直接注册请求。切换 `true` / `false` 后按同样方式应用。已有显式配置 `true` 的实例仍保持开启，不会被默认值覆盖。非法值会阻止 API 启动。

该开关不限制已有账号登录、管理员初始化、CSV 创建队伍、队伍邀请激活或队伍 Token 登录，也不控制 OIDC 首次登录创建身份。管理员仍可签发平台注册邀请码，但关闭期间不能使用；恢复注册后，仍在有效期内且未核销的码可继续使用。

**OIDC 登录：**设置准确的 `SYSFIELD_AUTH_ORIGIN`，回调自动为该 origin 加 `/auth/oauth/callback`。保留 `SYSFIELD_AUTH_MODE=oidc`，按实际身份提供方填写 `OAUTH_*`。client ID、issuer、回调地址和授权字段必须匹配部署，不能直接沿用示例域名。

**服务组：**`access` 启用接入与本地执行 agent；`observe` 启用观测源及消费者；`archive` 额外启用本地压缩。压缩保留原始证据，不自动释放源配额。无观测的开发环境可设 `PROFILES=access`，显式空值只启用基础服务；减少配置不会自动停止已运行的其他服务组。

多 worker 形态下，纯控制面把 `PROFILES` 设为空：它不运行本机 Sysbox，也不运行本机 Tetragon；`gateway`、`loki`、`grafana` 不受 profile 控制，仍然启动。`observe` 在每台 worker 上启用，观测盘、链路令牌和控制面登记见[三机部署](../get-started/distributed.md#34-启用观测服务)与[跨 worker 观测](../concepts/workers-and-placement.md#跨-worker-观测)。

修改配置后运行 `make config-check`。

Makefile 与 CLI 通过同一解析器读取配置，不将 dotenv 当作 shell/Make 代码执行。显式指定 `ENV_FILE`、`PROJECT` 或 `PROFILES` 时仍需满足实例身份校验。切换实例使用 `ENV_FILE=/absolute/path/to/instance.env`，不要仅改 project 名来迁移数据；旧实例转换与卷映射见[命名与兼容性]()。

### 环境创建与就绪超时

基础 Compose 的 `SYSFIELD_APPLY_TTL` 默认由 `5m` 调整为 `25m`，为 WP portal 等
慢启动场景留出 Apply 收敛时间；`SYSFIELD_READY_TTL` 仍为 `30m`。这是所有使用该
Compose 默认值的 Assignment 的部署配置变化，不改变服务二进制自身的默认值。
已有实例显式设置的环境变量优先；调整后须重新创建 API 容器才能生效。慢启动的
健康检查仍需在上述窗口内结束；回滚时可显式设置 `SYSFIELD_APPLY_TTL=5m`。

### 当前名称

| 用途 | 当前入口 |
| --- | --- |
| CLI | `./sysfield`、`scripts/sysfield.py` |
| 比赛 API/控制器 | `sysfield-match`，Compose 服务 `api` |
| 能力网关 | `sysfield-gateway`，服务 `gateway` |
| 接入数据面 | `sysfield-access`，服务 `access` |
| 观测消费者 | `sysfield-observation-consumer`，服务 `observation-consumer` |
| worker 归档只读服务 | `sysfield-observation-reader`，worker 栈服务 `observation-reader`，见[跨 worker 观测](../concepts/workers-and-placement.md#跨-worker-观测) |
| 本地压缩 | `sysfield-archive-worker`，服务 `archive-worker` |
| 配置 | `SYSFIELD_*`，新实例数据目录 `.sysfield/`、数据库默认 `sysfield` |
| 浏览器 | `sysfield_session`、`sysfield_oauth_flow`；主题 `sysfield_match_theme` |
| Go 模块 | 根 `git.pku.edu.cn/oslab/sysfield`，服务追加 `/services/match` |
| 契约与构建 | `services/match/api/sysfield.v1.yaml`、`deploy/images/sysfield.Dockerfile` |

前端 package 名称保持 `@sysfield/*`。比赛前端现在直接部署于独立域名根路径；旧 `/match` 路径已移除，不提供兼容跳转。认证和 API 路径仍为 `/auth/`、`/v1/`。现行部署见[比赛应用部署](../guides/web-entrance.md#独立域名与应用入口)。

## worker 环境文件与前提

- worker 上有 Docker 与 Compose 插件、Python 3 与 PyYAML、`SYSBOX_IMAGE`、后端发布镜像 `SYSFIELD_IMAGE`、`postgres:16-alpine`，以及与控制面同一版本的 worker 包。worker 不需要仓库 checkout：在控制面的仓库里执行 `python3 scripts/worker_bundle.py --output sysfield-worker.tgz`，把这个包解压到 worker 上的一个目录，下文 worker 上的命令都在该目录执行。包里只有初始化工具、worker 栈和它们的配置，不含环境文件。
- 控制面与每个 worker 之间有一张管理网络。控制面访问 worker 的 Sysbox API、接入网关控制口、子网库存和观测只读服务；worker 访问控制面 `gateway` 的观测写入口（控制面上以 `SYSFIELD_GATEWAY_HOST_ADDR` 监听管理地址）。worker 之间不需要互通。
- worker 的 `/run` 是共享挂载（systemd 宿主的默认状态），host-supervisor 需要它来管理网络命名空间。
- 赛题镜像由 worker 上的 Docker 按赛题声明的来源拉取，worker 需要能访问对应的镜像仓库，或事先载入镜像。

worker 的环境文件：

```dotenv
SYSFIELD_NODE_ROLE=worker
COMPOSE_PROJECT_NAME=sysfield-worker
SYSFIELD_DATA_DIR=/var/lib/sysfield-worker
SYSFIELD_IMAGE=<后端发布镜像，与控制面相同>

# 本机的 Sysbox
SYSBOX_IMAGE=<Sysbox 镜像>
SYSBOX_AGENT_ID=worker-01
SYSBOX_API_TOKEN=<本 worker 专用>
SYSBOX_POSTGRES_PASSWORD=<本 worker 专用>
SYSBOX_API_HOST_ADDR=<本机管理地址>
SYSBOX_AGENT_API=http://<本机管理地址>:39876

# 接入网关与子网库存
SYSFIELD_WG_CONTROL_TOKEN=<本 worker 专用，至少 32 字符>
SYSFIELD_WG_PRIVATE_KEY=<本 worker 专用，openssl rand -hex 32>
SYSFIELD_WG_ENDPOINT=<参赛者可达的本机地址>:39820
SYSFIELD_WG_LISTEN_ADDR=<本机管理地址>:39881
SYSFIELD_INVENTORY_HOST_ADDR=<本机管理地址>

# 观测源与观测链路（observe profile；worker 默认 access observe）
PROFILES=access observe
SYSFIELD_TETRAGON_IMAGE=<固定版本的观测源镜像>
SYSFIELD_OBS_VOLUME_ID=<本机观测盘的卷标识>
SYSFIELD_OBSERVATION_LINK_TOKEN=<本 worker 专用，至少 32 字符；与控制面条目一致>
SYSFIELD_OBSERVATION_LINK_HOST_ADDR=<本机管理地址>
SYSFIELD_OBSERVATION_INGEST_URL=http://<控制面管理地址>:39882/internal/observation-ingest
```

worker 的 Sysbox API 只发布在 `SYSBOX_API_HOST_ADDR` 上，没有默认值：它能创建和销毁拓扑，不能出现在参赛者可达的地址上。Sysbox 状态库只监听本机回环。专用观测盘的要求与单机相同，见[观测存储](../concepts/observation.md#观测磁盘安全门槛)；不需要观测的 worker 设 `PROFILES=access`。

`SYSFIELD_NODE_ROLE=worker` 只决定 `./sysfield sysbox …` 与 `scripts/compose.py` 使用 [worker 栈](../../deploy/worker/compose.yaml)；Sysbox 的初始化步骤与单机完全相同。
