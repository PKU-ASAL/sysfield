# sysfield

面向 Agent 的网络安全竞赛与评测平台。在多节点网络环境中组织比赛，管理环境、接入、目标计分和授权观测，并支持行为分析与历史取证。

本仓库维护比赛平台 sysfield-match：Go、PostgreSQL 与 React/Vite，依赖 Sysbox 编排环境、WireGuard 提供接入、Tetragon 采集规范观测。公开网站与 Benchmark 已迁入独立的 `sysevolve-project-page` 仓库，统一以 sysevolve 品牌维护。

## 快速开始

准备 Linux 宿主、Docker/Compose、Python 3 和已验证的 Sysbox API/agent 镜像。默认启用接入与观测，还需要可用的 WireGuard/TUN、Tetragon 镜像及[独立观测盘](docs/concepts/observation.md#观测磁盘安全门槛)。完整前提、配置项和认证方式见[部署指南](docs/guides/deploy.md)。

在仓库根目录执行：

```sh
cp .env.example .env
chmod 600 .env
# 编辑 .env；示例中的空密钥和占位路径不能直接启动。
make bootstrap
make health
```

`make bootstrap` 是幂等的首次部署入口：校验配置、初始化 Sysbox 宿主身份，然后构建并启动前后端及依赖。镜像不在本机时按 `SYSBOX_IMAGE` 自动拉取，离线宿主可用 `NO_PULL=1`。完成后访问 `http://127.0.0.1:39888`。

## 常用命令

所有命令均在仓库根执行，作用于 `.env` 指定的实例；`make help` 会按使用场景列出常用目标。

| 场景 | 命令 |
| --- | --- |
| 查看状态与健康 | `make status`、`make health` |
| 跟踪日志 | `make logs SERVICE=api TAIL=200` |
| 启动或更新全栈 | `make up` |
| 只更新应用 | `make deploy`；只更新前端用 `make deploy SERVICE=web` |
| 只重启进程 | `make restart SERVICE=gateway` |
| 停止服务（保留数据） | `make down` |
| 归档全部比赛并等待资源释放 | `make reset` |
| 备份平台数据库 | `make backup-db BACKUP_DIR=/private/backups` |
| 导入赛题或运行比赛 | `make scenario-import S=...`、`make campaign ACTION=up F=...` |

操作另一个实例时追加 `ENV_FILE=/absolute/path/to/instance.env`，例如 `make status ENV_FILE=/absolute/path/to/instance.env`。归档会保留成绩与记录；`make down` 只停服务，不等于归档。

## 多机部署与检测评分

生产形态是 1 台控制节点加若干台 worker（每台 worker 带自己的一套 Sysbox），完整步骤见[三机部署](docs/get-started/distributed.md)。`./sysfield` 是控制节点和 worker 上的运维入口：

| 场景 | 命令 |
| --- | --- |
| 体检实例（只读，有失败时退出码为 2） | `./sysfield doctor` |
| 在 worker 上生成秘密、`worker.env` 和 join 文件 | `./sysfield worker init <名字> --advertise <管理地址> ...` |
| 在 worker 上一步启动 Sysbox 与本机服务 | `./sysfield worker up --env-file worker.env` |
| 在控制面登记 worker（先探测再写入） | `./sysfield worker add --from worker.join.json`，另有 `list`、`cordon`、`uncordon`、`capacity`、`adopt` |
| 为一场比赛启动检测与评分（预览模式） | `./sysfield detector up <比赛 ID> --admin <管理员>` |
| 切到发布、停止 | `./sysfield detector publish <比赛 ID> --confirm <比赛 ID>`、`./sysfield detector down <比赛 ID>` |

检测服务和评分服务的行为见[检测指南](docs/concepts/detection.md)，部署见[检测 Docker 部署](deploy/detector/README.md)。`.env.example` 里没有 `#` 的行是必须确认的项，带 `#` 的是缺省值；数据放在哪里见[部署与配置](docs/guides/deploy.md#数据放在哪里)。

## 开发

前端热更新使用 `make dev`，后端与依赖先由 `make up` 提供。构建、检查、测试和提交要求见[贡献指南](CONTRIBUTING.md)。

## 进一步阅读

[部署与升级](docs/guides/deploy.md) · [比赛运行](docs/concepts/competition-model.md) · [架构](docs/concepts/architecture.md) · [运维](docs/guides/run-a-competition.md) · [检测服务](docs/concepts/detection.md) · [三机部署](docs/get-started/distributed.md) · [贡献与测试](CONTRIBUTING.md) · [完整文档](docs/README.md)

仓库以 `apps/match/`、`services/match/` 分隔比赛前端与后端，详细布局见架构指南。文档以所在分支为准；未来能力、历史资料和[许可状态](CONTRIBUTING.md#许可与来源)分别说明，不等同当前实现。

赛题发布顺序、前置题 AND 解锁与赛中统一开放/关闭见[赛题发布与解锁](docs/guides/run-a-competition.md#赛题发布与解锁)。
