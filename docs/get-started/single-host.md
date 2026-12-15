---
title: 单机首次启动
description: 在一台宿主机上准备、初始化并启动完整的比赛平台。
---

# 单机首次启动

本页走完一台宿主机从准备到第一次启动：前提、Sysbox 首次初始化、启动与检查。配置项见[配置参考](../reference/configuration.md)，分布式部署见[分布式部署](distributed.md)，运行实例和升级见[部署与运行](../guides/deploy.md)、[升级](../guides/upgrade.md)。

## 部署前提

- 明确目标 Linux 宿主、Compose project、绝对数据目录、数据库卷及服务身份。已有实例不能只改 project 名来“迁移”。
- 安装 Docker 与支持本仓库 Compose 配置的插件，以及 Python 3、PyYAML 和 GNU make（`./sysfield up`、`deploy`、`health`、`config-check` 等运维命令由 Makefile 实现，没有 make 会报 `No such file or directory: 'make'`）；真实环境还需匹配的 Sysbox API/host-supervisor/agent 镜像。三者必须使用同一已验证版本。没有出站网络的机器先把镜像 `docker load` 进来，再用 `./sysfield up --offline`（只用本机镜像，不构建不拉取）。
- `access` 需要 WireGuard/TUN 与所需网络权限。宿主已有 VPN 或相同接口时先检查冲突；不要在共享主机上运行真实 E2E。
- 默认启用 `observe`，必须准备固定版本 Tetragon 镜像、内核采集能力及[独立观测盘](../concepts/observation.md#观测磁盘安全门槛)。普通目录不能替代专用文件系统。
- 网络、Docker socket、宿主 PID 和特权挂载见 Compose 的 `x-sysfield-host-access`；这些服务不是普通无特权 Web 容器。

## 新版 Sysbox 首次初始化

`sysbox-runtime-v1` 部署包含同版本 API、host-supervisor 和非 root agent。
仅 host-supervisor 持有 Docker socket、宿主网络权限、host 私钥与 canonical 数据库访问；
agent 使用 UID/GID 32000、只读根文件系统、清空 capabilities 和 no-new-privileges。
API 保留 issuer 私钥，agent 仅持自己的通信身份、session、公钥与宿主 socket。

新实例先 `./sysfield init --mode single --origin <公开地址> --data-dir <数据目录> --image <后端镜像> --web-image <web 镜像>` 生成 `.env`（随机密钥已写好），核对后执行（Python 需要 PyYAML；镜像不在本机时会按 `SYSBOX_IMAGE` 拉取，离线环境加 `--no-pull`）：

```sh
./sysfield sysbox bootstrap
```

`./sysfield sysbox bootstrap` 依次执行 `./sysfield sysbox check`、准备签名配置、启动
`sysbox-api` 并等待健康、注册宿主身份、复核完成状态，最后构建并启动全栈、
检查入口健康。需要分步排查时用同一入口：

```sh
./sysfield sysbox check      # 只读；输出阶段、缺失项、冲突类别与允许动作
./sysfield sysbox prepare
./sysfield up --service sysbox-api   # 仅启动 API；等待其健康后再注册（需镜像已在本机）
./sysfield sysbox enroll
./sysfield sysbox check      # 核对完成状态；不会再次注册
./sysfield up
./sysfield health
```

`check` 不写文件、不注册身份，退出码 `0` 表示没有阻断项，`1` 表示存在冲突或
无法证明的状态。`prepare`/`enroll` 会在实例锁内重新检查，不信任先前的报告；
实现上以同一段 POSIX 步骤同时承载只读分类与幂等发布，避免检查与写入漂移。

初始化在实例数据根创建 `sysbox-security`、`sysbox-agent`、`sysbox-host` 和
`sysbox-socket`；配置和 key 保留 root 属主。文件经同目录临时文件、正确权限、
文件同步、原子重命名与目录同步发布，`prepared` 完成标记最后发布并在报告成功前
结合实际文件复核。已存在且内容相同的文件保持不变；内容不同则阻断，绝不覆盖。
`prepare` 不覆盖已经初始化的密钥或配置，也不会在 authority 不完整时推导或生成
替代密钥；残缺 authority 只诊断，等待人工或 Sysbox 侧可核验恢复。

`enroll` 不覆盖已安装身份。host/worker 只有一份时，必须能由持久 enrollment
文件或显式 `--identity` 证明缺失副本与保留身份一致，才补齐另一份；无法证明时
阻断。两份一致时重复执行成功且不重复注册。注册前先持久写入 intent 标记：
注册响应丢失、本地凭据不完整时保留 `registration_unknown` 并阻断，不会盲目重注册；
只有在 `identity.inprogress` 中留下完整、匹配本实例的凭据时才原子提升为
enrollment 并继续安装。已有明确属于本实例的新协议注册文件，可显式传入
`enroll --identity /private/identity.json`。不得用此步骤替换仍持有资源的旧 agent：
先按原版本完成资源清理、离线备份并核对身份，再安排迁移。初始化后修改数据库或
provider 配置（含 `deploy/config/sysbox/*.local.yaml`）时，先停止 `sysbox-api`、
`sysbox-host`、`sysbox-agent`，再执行 `./sysfield sysbox reconfigure`：它只重新发布
漂移的生成配置并输出新旧摘要，不动密钥、authority 与身份；其他冲突仍阻断。
修改 Agent ID 涉及身份，不能用它完成。

`check`/`prepare`/`enroll` 的输出只含阶段、路径、权限、摘要和冲突类别，不输出
身份原文、密钥、数据库口令或完整私有配置。实例锁只协调本工具的初始化进程，
不能约束任意外部 Docker 操作；维护窗口与运行服务状态检查仍是必要边界。
若注册可能已被受理但本地没有完整凭据，本阶段不提供 Sysbox 侧核验/恢复能力，
必须由人工使用显式身份或目标版本提供的恢复能力处理，不能通过重新注册绕过。

这次默认初始化只启用 Docker。VM overlay 不代表已验证 Firecracker/libvirt 新宿主协议；
启用前另行准备宿主 provider 配置、签名 guest helper、制品与隔离宿主验收。

## 日常启动与检查

已完成初始化的实例只需启动现有栈；身份初始化只在首次部署或显式迁移时执行：

```sh
./sysfield config-check
./sysfield up
./sysfield status
./sysfield health
```

`config-check` 只证明配置可解析；`health` 检查站点健康、会话入口和 readiness，不能代替每个观测源的实际 ready 状态。到管理端核对数据库、Sysbox、接入和观测状态，再组织比赛。

`./sysfield up` 会构建并启动所选栈及依赖。默认只运行一个比赛 API/控制器，以及本机的一套 Sysbox（多 worker 时每个 worker 各有一套，见[多宿主运行](../concepts/workers-and-placement.md)）；worker 数量改变并行度，不代表可启动多个控制器。
