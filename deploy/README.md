# 部署 sysfield-match

本指南负责准备实例和启动服务；发布、排障、备份与恢复见[运维指南](../docs/operations.md)。配置默认值以 [`.env.example`](../.env.example) 与 [`compose.yaml`](compose.yaml) 为准。

## 部署前提

- 明确目标 Linux 宿主、Compose project、绝对数据目录、数据库卷及服务身份。已有实例不能只改 project 名来“迁移”。
- 安装 Docker 与支持本仓库 Compose 配置的插件；真实环境还需匹配的 Sysbox API/agent 镜像。两者必须使用同一已验证版本。
- `access` 需要 WireGuard/TUN 与所需网络权限。宿主已有 VPN 或相同接口时先检查冲突；不要在共享主机上运行真实 E2E。
- 默认启用 `observe`，必须准备固定版本 Tetragon 镜像、内核采集能力及[独立观测盘](../docs/observation-storage.md#观测磁盘安全门槛)。普通目录不能替代专用文件系统。
- 网络、Docker socket、宿主 PID 和特权挂载见 Compose 的 `x-cyberfield-host-access`；这些服务不是普通无特权 Web 容器。

## 配置实例

在仓库根执行：

```sh
cp .env.example .env
chmod 600 .env
```

编辑 `.env`，至少核对：实例身份与数据根、HMAC 主密钥、两个数据库、Sysbox 地址及镜像、WireGuard 身份/控制凭据/公开端点、认证模式和管理员初始化参数、观测盘卷标及可观测服务密码。不要将填写后的文件提交到仓库。

| 设置 | 规则 |
| --- | --- |
| `COMPOSE_PROJECT_NAME` | 新实例示例为 `sysfield-match`；已有实例保留原值 |
| `CYBERFIELD_DATA_DIR` | 归属明确的持久绝对路径，不能指向另一实例 |
| `PROFILES` | 空格分隔，默认 `access observe`；显式空值只启用基础服务 |
| `access` | 接入数据面与本地 Sysbox agent |
| `observe` | Tetragon、归档消费者及观测相关组件 |
| `archive` | 可选本地压缩 worker，不上传或删除原始证据 |
| `test` | 仅用于一次性数据库测试，不用于生产部署 |

Makefile 与 CLI 通过同一解析器读取配置，不将 dotenv 当作 shell/Make 代码执行。显式指定 `ENV_FILE`、`PROJECT` 或 `PROFILES` 时仍需满足实例身份校验。旧拼写说明见[命名与兼容性](../docs/compatibility.md)。

## 检查并启动

完成上述准备后：

```sh
make config-check
make up
make status
make health
```

`config-check` 只证明配置可解析；`health` 检查站点健康、会话入口和 readiness，不能代替每个观测源的实际 ready 状态。到管理端核对数据库、Sysbox、接入和观测状态，再组织比赛。

`make up` 会构建并启动所选栈及依赖。默认只运行一个比赛 API/控制器和一个与 agent 配套的 Sysbox API；worker 数量改变并行度，不代表可启动多个控制器。

## 生产入口与可选组件

`images/web.Dockerfile` 构建 Astro website 与比赛 UI，nginx 托管 `/`、`/benchmark/`、`/en/benchmark/` 和 `/match/`，并代理 API。`apps/benchmark` 只用于开发预览，不额外部署一套站点。公网入口应使用可信反向代理/TLS 与实际外部 origin；不要将内部观测端口当作公开服务。

- VM 支持默认关闭，启用前阅读 [VM overlay](vm/README.md)，逐项验证匹配的 provider、镜像和制品。
- 观测压缩由 `archive` profile 显式启用，先阅读[存储维护](../docs/observation-storage.md#本地压缩维护进程)。
- `deploy/dsh` 是[独立工具](dsh/web/README.md)，其模型配置与主平台分开。

## 升级约束

数据库迁移追加且固定校验和。迁移 `019_match_aggregate.sql` 对迁移前数据库有空 Campaign 要求；含旧比赛的实例应保留兼容版本并按[升级指南](../docs/operations.md#升级与回滚)审计路径，不能删除业务行来强行通过。已完成该迁移的实例不因本次品牌或目录整理而重新建库。

备份必须覆盖两个数据库、Sysbox home、规范观测归档及 ownership、消费者状态、取证包和服务身份。完整操作统一见[备份与恢复](../docs/operations.md#备份与恢复)。
