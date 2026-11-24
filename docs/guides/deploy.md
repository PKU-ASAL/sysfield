---
title: 部署与运行
description: 实例的目录与数据布局、日常运行、体检和可选组件。
---

# 部署与运行

首次启动见[单机首次启动](../get-started/single-host.md)，分布式见[分布式部署](../get-started/distributed.md)，升级见[升级](upgrade.md)，对外入口见[Web 入口与审计](web-entrance.md)。

## 部署目录

仓库把平台运行、可选能力、独立基础设施、工具和测试分开保存。`deploy/compose.yaml`
仍是平台的唯一基础 Compose 入口；其余目录不会被默认启动。

| 目录 | 用途 | 默认状态 |
| --- | --- | --- |
| `compose.yaml`、`config/`、`images/`、`nginx/` | sysfield-match 平台、观测和入口 | 平台部署使用 |
| `worker/` | 远端 worker 宿主栈，见[多宿主运行](../concepts/workers-and-placement.md) | 仅 worker 宿主使用 |
| `detector/` | 检测服务与评分服务，每场比赛一套，见[检测 Docker 部署](../../deploy/detector/README.md) | 独立启动，不属于基础 Compose |
| `optional/vm/` | 赛题 VM 的 Firecracker/libvirt Compose overlay | 关闭，显式选择 |
| `infrastructure/panabit/` | 独立的 Panabit 流量审计基础设施约定 | 独立部署 |
| `tools/dsh/` | dsh 工具容器及其技能 | 不属于控制面 |
| `test/soak/` | 隔离 soak 测试运行器镜像 | 仅测试 |

平台的持久运行数据、虚机磁盘、Panabit 安装介质和授权文件放在仓库外的明确路径；
不要把这些运行状态写入 `deploy/`。

### 数据放在哪里

一台主机上有三类持久数据，位置不同，规划磁盘时要分别对待：

| 数据 | 位置 | 说明 |
| --- | --- | --- |
| 实例数据根目录 | `SYSFIELD_DATA_DIR`（必填，建议 `/data/sysfield/<project>`） | 观测归档与导出（`campaigns/`、`observation-consumers/`、`exports/`）、Sysbox 状态与缓存（`sysbox/`、`cache/sysbox/`、`sysbox-*`）。 |
| Docker 命名卷 | Docker 的 `data-root`（缺省 `/var/lib/docker`） | `sysfield-pg`（比赛数据库）、`sysfield-service-tokens`、`sysfield-observation-identity`、`sysfield-process-state`、`loki-data`、`prometheus-data`、`sysbox-postgres-data`、`grafana-data`。 |
| 入口宿主日志 | `/var/log/nginx/` | [Web 访问审计](web-entrance.md#web-访问审计)的 JSON 日志；日志轮转由宿主的 logrotate 管理。 |

要点：

- **根分区小的主机，要在首次启动前**把 Docker 的 `data-root` 设到大盘（`/etc/docker/daemon.json` 的 `"data-root"`，重启 Docker 后生效），否则比赛数据库和 Loki 会写在根分区上。已有实例改 `data-root` 需要停服并迁移卷，按[备份与恢复](backup-restore.md#备份与恢复)的流程做，不要在比赛期间改。
- Prometheus 的保留期和大小上限由 `PROMETHEUS_RETENTION_TIME`、`PROMETHEUS_RETENTION_SIZE` 限制（缺省 15 天、5GB）。
- 把审计日志放到大盘：创建 `/data/sysfield/logs/nginx/`，属主与 nginx 日志属主一致，把示例里 `sysfield-audit.log` 的 `access_log` 路径改过去，并为该目录添加 logrotate；`nginx -t` 通过后 reload。示例默认仍用 `/var/log/nginx/`，因为那里已有宿主的轮转配置。
- `SYSFIELD_DATA_DIR` 一旦确定就不要改：已有的观测归档和 Sysbox 状态都在它下面，换目录等于换了一个空实例。

本指南负责准备实例和启动服务；升级与回滚见[升级与回滚](upgrade.md)，备份与恢复见[备份与恢复](backup-restore.md)，排障见[卡住处置](../runbooks/stuck-environments.md)与[资源不足](../runbooks/resource-shortage.md)。配置默认值以 [`.env.example`](../../.env.example) 与 [`compose.yaml`](../../deploy/compose.yaml) 为准。

## 原则

- 运行态健康只由当前实例的真实证据证明，不用历史报告、测试次数或上一次成功推断。
- 资源意图只认持久 journal。不手工改数据库、不删除迁移或 journal 行、不用 force 绕过释放证明。
- 所有命令从仓库根执行，并显式指定实例的 `--env-file`；配置、Compose project、数据根和数据库卷必须属于同一实例。
- 发布和升级先在隔离实例演练，保留可恢复的备份；生产变更记录实例、版本、证据和真实计数。

## 运行实例

默认 profiles 为 `access observe`；启用观测前先完成[独立磁盘准备](../concepts/observation.md#观测磁盘安全门槛)。

```sh
./sysfield config-check
./sysfield status
./sysfield health
./sysfield logs --service api --tail 100
```

`./sysfield health` 默认使用 `SYSFIELD_AUTH_ORIGIN`，显式 `--web-url` 可覆盖探测地址；健康探测不代表真实环境或观测事件已完整验收。

发布语义：

```sh
./sysfield deploy                 # 构建并更新 api gateway web，不重启依赖
./sysfield deploy --service web     # 只更新前端
./sysfield restart                # 仅重启进程，不替代重建或配置更新
./sysfield down                   # 停止栈并保留数据卷，不执行比赛归档
```

使用已验证的既有镜像发布时，在受保护的 `.env` 中配置 `SYSFIELD_WEB_IMAGE`，通过统一 Compose 入口启动，不重新构建：

```sh
./sysfield compose --env-file .env -- up -d --no-deps --no-build web
./sysfield health
```

生产 Web 镜像只包含比赛 UI；公开网站与 Benchmark 独立发布。入口、路由和同源代理见[应用部署](web-entrance.md#独立域名与应用入口)。

## 体检：`./sysfield doctor`

一条只读命令，一次报完整个实例的问题；不改任何东西，也不打印任何秘密（只说哪个变量有问题）。输出每项是 `ok`、`warn` 或 `FAIL`，有失败时退出码为 2。

| 检查 | 内容 |
| --- | --- |
| 环境文件 | 权限是否过宽（应为 0600）；compose 要求的变量是否都已设置（从 `deploy/compose.yaml` 读取，不另维护清单）；主密钥、WireGuard 私钥、控制令牌的长度和格式；数据库、Grafana 密码是否还是缺省或过于简单的值 |
| 磁盘 | 数据根目录和 Docker 存储（`docker info` 的 `DockerRootDir`）剩余空间，低于 20 GiB 或 10% 告警 |
| worker | 登记在数据库（`SYSFIELD_WORKER_REGISTRY=database`，数据根下有 `workers.backend`）时不在此探测（令牌只在数据库里），只提示用 `./sysfield worker list --admin …` 查看，并提醒环境文件里仍残留的旧 worker 变量；登记在 `workers.json` 或环境变量时，逐台检查是否以自己的名字应答 Sysbox、接入网关与观测读端是否可达、子网库存是否应答，未设置 `capacity` 或已 `cordoned` 会提示，手写变量与 `workers.json` 同时存在会报失败。登记与管理见[管理 worker](workers.md) |
| API | `/health`、`/ready` |
| 检测与评分 | 每个 `<数据根>/detector/<比赛>/`：四个密钥文件是否齐全且不可被所有人读取、发布模式、检测服务 `/healthz`、评分报告是否新鲜且无错误 |
| 容器 | 本实例的容器是否都在运行、有无 `unhealthy` |

**服务凭据到期以平台为准。** `doctor` 用一次性容器运行只读命令 `service-credential-status`，读取平台自己的列表（状态 `active`/`expired`/`revoked`/`issuer_disabled` 和到期时间；不含令牌），所以管理页里的撤销、重签、签发者被停用都能被看到：没有可用凭据报失败，剩 7 天内告警。`detector up` 在 `detector.env` 里记下签发时使用的管理员（`CREDENTIAL_ADMIN`）供它查询；查询不到（没有记录、平台不可达、`--no-containers`）时退回到签发时记下的推算值并标明 `recorded estimate`。轮换时先签发新的、再撤销旧的：同一身份有多张时 `doctor` 取最晚到期的有效那张。

## 生产入口与可选组件

`images/web.Dockerfile` 仅构建比赛 UI，nginx 托管 `/` 并代理认证、API 和观测。不提供旧路径兼容跳转。公开网站与 Benchmark 由 sysevolve-project-page 独立发布，见[应用部署](web-entrance.md#独立域名与应用入口)。公网入口应配置 HTTPS 与实际认证 origin，不改变已有实例身份或数据卷。

- VM 支持默认关闭，启用前阅读 [VM overlay](../../deploy/optional/vm/README.md)，逐项验证匹配的 provider、镜像和制品。
- 观测压缩由 `archive` profile 显式启用，先阅读[存储维护](../concepts/observation.md#本地压缩维护进程)。
- `tools/dsh` 是[独立工具](../../deploy/tools/dsh/web/README.md)，其模型配置与主平台分开。
- `infrastructure/panabit` 是独立的[旁路审计基础设施](../../deploy/infrastructure/panabit/README.md)，不随比赛生命周期启动或清理；20G 分区的存储约定见其[存储布局](../../deploy/infrastructure/panabit/storage-layout.md)。

## 绑定 Assignment 的私有输入

最新 Sysbox host-supervisor 使用固定环境，旧 Agent 的自定义环境变量不应作为凭据通道。常规业务可将 HCL 引用改为 `secret://input/<name>`，由管理员在私有部署环境设置 `SYSFIELD_RUNTIME_INPUTS_JSON`：对象键为 assignment ID，值为 `{ "revision": "<完整 Sysbox sha256 revision>", "inputs": { "<名称>": "<私有值>" } }`。先发布、创建 assignment，再配置凭据，最后显式开场；明文不进入场景包或应用数据库。

绑定仅适用于指定 assignment 和不可变 revision；不能覆盖 `team_index` 或现有 flag 输入。首次准入与历史代际重放使用同一来源，全部值计入原有输入摘要。已接受操作未结束前移除或更换值会被摘要检查拒绝，不能用配置变更重放另一份秘密。配置错误不回显输入值。该入口是受信任部署配置，不是参赛者 API，也不向新场景自动授予旧凭据。
