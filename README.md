# sysfield

面向 Agent 的网络安全竞赛与评测平台。在多节点网络环境中组织比赛，管理环境、接入、目标计分和授权观测，并支持行为分析与历史取证。

公开主站提供赛事、项目和评测入口；比赛平台 sysfield-match 使用 Go、PostgreSQL 与 React/Vite，依赖 Sysbox 编排环境、WireGuard 提供接入、Tetragon 采集规范观测。benchmark 已具备展示组件与离线发布工具，目前尚无公开评测结果。

## 快速开始

### 启动比赛平台

准备 Linux 宿主、Docker/Compose、Python 3 和已验证的 Sysbox API/agent 镜像。默认启用接入与观测，还需可用的 WireGuard/TUN、Tetragon 镜像及[独立观测盘](docs/observation-storage.md#观测磁盘安全门槛)。具体要求见[部署指南](deploy/README.md)。

在仓库根目录执行：

```sh
cp .env.example .env
chmod 600 .env
# 按下文填写 .env；示例中的空密钥和占位路径不能直接启动。
make config-check
python3 scripts/sysbox_setup.py prepare
python3 scripts/compose.py -- up -d --pull never sysbox-api
python3 scripts/sysbox_setup.py enroll
make up
make health
```

默认访问 `http://127.0.0.1:39888`：主站位于 `/`，评测位于 `/benchmark/`，比赛与管理入口位于 `/match/`。远程访问时应配置实际域名、HTTPS 和匹配的认证 origin。

### 仅开发或预览主站

需要 Node.js 22 和 pnpm 10.20.0，无需启动比赛后端：

```sh
corepack enable
corepack prepare pnpm@10.20.0 --activate
pnpm install --frozen-lockfile
pnpm --filter @sysfield/website dev
```

独立开发可用 `make dev APPS="website benchmark match"`；生产可按应用组合部署，支持独立域名和统一域名分路径，见[应用部署](docs/app-deployment.md)。

比赛 UI 和评测站分别使用 `@sysfield/match`、`@sysfield/benchmark`。完整开发与测试要求见[贡献指南](CONTRIBUTING.md)。

## 常见运行配置

Makefile 默认读取根目录 `.env`。完整参数和注释见 [`.env.example`](.env.example)，常用项如下：

| 配置 | 用途 |
| --- | --- |
| `COMPOSE_PROJECT_NAME` | 实例名，新实例示例为 `sysfield-match` |
| `SYSFIELD_DATA_DIR` | 实例持久数据的绝对路径 |
| `SYSFIELD_WEB_PORT` | Web 入口端口，默认 `39888` |
| `SYSFIELD_AUTH_MODE` | `local` 本地认证或 `oidc` 身份提供方登录 |
| `SYSFIELD_AUTH_ORIGIN` | 浏览器实际访问的完整来源，local 模式必填 |
| `SYSBOX_IMAGE` | API/agent 共用的已验证镜像，部署时固定版本 |
| `SYSFIELD_WG_ENDPOINT` | 参赛者可达的 WireGuard 地址和端口 |
| `PROFILES` | 可选服务组，默认 `access observe` |

首次部署还必须填写主密钥、WireGuard 私钥及控制凭据、数据库和 Grafana 密码；这些不由表中的默认值代替。已有实例必须保留原 project、数据根与持久身份。

**本地认证：**设置 `SYSFIELD_AUTH_MODE=local`、匹配访问地址的 `SYSFIELD_AUTH_ORIGIN`，填写 `LOCAL_ADMIN_USERNAME` 和至少 16 字节的强密码 `LOCAL_ADMIN_PASSWORD`，并清空 `OAUTH_CLIENT_ID`。管理员初始化后可从部署环境移除初始密码，重启不会重置数据库中的账号。

**OIDC 登录：**保留 `SYSFIELD_AUTH_MODE=oidc`，按实际身份提供方填写 `OAUTH_*`。client ID、issuer、回调地址和授权字段必须匹配部署，不能直接沿用示例域名。

**服务组：**`access` 启用接入与本地执行 agent；`observe` 启用观测源及消费者；`archive` 额外启用本地压缩。压缩保留原始证据，不自动释放源配额。无观测的开发环境可设 `PROFILES=access`，显式空值只启用基础服务；减少配置不会自动停止已运行的其他服务组。

修改配置后运行 `make config-check`。切换实例使用 `ENV_FILE=/absolute/path/to/instance.env`，不要仅改 project 名来迁移数据。新安装使用 `SYSFIELD_*` 和 `./sysfield`；旧实例必须先按[迁移说明](docs/compatibility.md)转换配置并核对持久卷映射。

## 常用运维命令

以下命令均在仓库根执行，作用于 `.env` 指定的实例：

| 命令 | 作用 |
| --- | --- |
| `make help` | 查看全部命令 |
| `make config-check` | 校验 Compose 配置，不输出密钥 |
| `make up` | 构建并启动所选栈及依赖 |
| `make status` | 查看服务状态，包括已停止服务 |
| `make health` | 检查入口健康、会话接口与 readiness |
| `make logs SERVICE=api TAIL=100` | 跟踪 API 日志；可换为 `gateway`、`web` 等 |
| `make deploy` | 重建并更新 `api gateway web`，不重启数据库等依赖 |
| `make deploy SERVICE=web` | 仅重建并更新前端 |
| `make restart SERVICE=gateway` | 仅重启网关，不重新构建 |
| `make down` | 停止服务并保留数据卷，不等于比赛归档 |
| `make backup-db BACKUP_DIR=/private/backups` | 仅备份比赛数据库，不是完整实例备份 |

例如，查看另一个已配置实例的状态：

```sh
make status ENV_FILE=/absolute/path/to/instance.env
```

启用 `archive` profile 后，需显式执行 `make deploy SERVICE=archive-worker`；默认 deploy 不包含该服务。使用已有镜像发布、旧服务名升级及完整恢复流程见[运维指南](docs/operations.md)。

关闭比赛会保留环境供取证，归档才触发资源清理。`make reset` 会归档**所选实例的全部比赛**并等待回收，不是普通重启命令；只有清理状态完成才能确认资源释放。

## 进一步阅读

[部署与升级](deploy/README.md) · [比赛运行](docs/campaign.md) · [架构](docs/architecture.md) · [贡献与测试](CONTRIBUTING.md) · [完整文档](docs/README.md)

仓库以 `apps/`、`services/match/`、`packages/` 分隔应用、后端与共享代码，详细布局见架构指南。文档以所在分支为准；未来能力、历史资料和[许可状态](CONTRIBUTING.md#许可与来源)分别说明，不等同当前实现。

赛题发布顺序、前置题 AND 解锁与赛中统一开放/关闭见[赛题发布与解锁](docs/scenario-release.md)。
