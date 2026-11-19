# 日常运维

本文只讲**运行中的实例怎么使用、怎么恢复**。首次安装、配置、升级与迁移见[部署与配置](deployment.md)；比赛生命周期见[比赛运行](campaign.md)；资源卡住时的判定规则见[卡住处置合同](stuck-handling.md)。

## 原则

- 运行态健康只由当前实例的真实证据证明，不用历史报告、测试次数或上一次成功推断。
- 资源意图只认持久 journal。不手工改数据库、不删除迁移或 journal 行、不用 force 绕过释放证明。
- 所有命令从仓库根执行，并显式指定实例的 `ENV_FILE`；配置、Compose project、数据根和数据库卷必须属于同一实例。
- 发布和升级先在隔离实例演练，保留可恢复的备份；生产变更记录实例、版本、证据和真实计数。

## 运行实例

默认 profiles 为 `access observe`；启用观测前先完成[独立磁盘准备](observation.md#观测磁盘安全门槛)。

```sh
make config-check
make status
make health
make logs SERVICE=api TAIL=100
```

`make health` 默认使用 `SYSFIELD_AUTH_ORIGIN`，显式 `WEB_URL` 可覆盖探测地址；健康探测不代表真实环境或观测事件已完整验收。

发布语义：

```sh
make deploy                 # 构建并更新 api gateway web，不重启依赖
make deploy SERVICE=web     # 只更新前端
make restart                # 仅重启进程，不替代重建或配置更新
make down                   # 停止栈并保留数据卷，不执行比赛归档
```

使用已验证的既有镜像发布时，在受保护的 `.env` 中配置 `SYSFIELD_WEB_IMAGE`，通过统一 Compose 入口启动，不重新构建：

```sh
python3 scripts/compose.py --env-file .env -- up -d --no-deps --no-build web
make health
```

生产 Web 镜像只包含比赛 UI；公开网站与 Benchmark 独立发布。入口、路由和同源代理见[应用部署](deployment.md#独立域名与应用入口)。

## 比赛日常操作

账号审批、报名、配对、赛题增删、开场、重置与结束操作见[比赛运行](campaign.md)。归档保留历史；只有 `assignment_cleanup=complete` 表示对应环境、接入和拓扑已释放，HTTP 202 只代表持久受理。

### 管理员单环境暂停、恢复与归档

操作目标是单个 Assignment，不改变全场赛题目录或其他环境；红蓝共享环境会同时受影响。操作要求管理员会话、CSRF、原因、幂等键及确认时的 generation/control_version。

- **暂停**：设置管理员锁、撤销接入与凭据，经 journal 停止资源；不是内存快照。
- **恢复**：比赛仍在进行、暂停和 peer 注销完成后，按原 generation 准备环境；不恢复旧凭据，不停掉别的环境腾位。失败环境仍需显式重置。
- **归档**：永久退休该 Assignment，清理各 generation 的运行资源，保留成绩与证据；不自动生成取证 ZIP。

执行中的 reset 与控制操作互斥。控制器重启后从持久工作继续；不要手工删除任务来解除状态。

## 资源执行与诊断

资源意图以数据库 journal 为准。未知受理不能换 key 重试；资源释放必须同时有运行完成与权威库存为空的证据。

管理端环境详情页的“运行位置”，或 `GET /v1/assignments/{assignment_id}/runtime`，给出一个环境在运行层的位置：每一代的拓扑名、所在 worker、最新一条运行日志（意图、状态、Run ID、错误码、尝试次数、已失败的重试次数）和诊断。它只读控制面自己的记录，不访问 worker。重置或清理迟迟不推进时，看最旧的一个诊断不是 `settled` 的代。

每个诊断值的含义、自动动作、人工动作和证据要求见[卡住处置合同](stuck-handling.md#2-诊断--自动动作--人工动作--证据)；本页不重复维护第二份判定表。需要判断“该等、该查还是该在 worker 上收尾”时，以该合同为准。

在确认目标实例后，可使用只读诊断工具；地址替换为该实例实际 Sysbox API：

```sh
python3 scripts/runtime_recovery.py \
  --project YOUR_INSTANCE_PROJECT \
  --env-file /absolute/path/to/instance.env \
  --sysbox-url http://127.0.0.1:39876 \
  --limit 10 \
  --evidence /absolute/private/runtime-evidence.json
```

退出码 0 表示检查完成，2 表示存在未知、变化或不完整证据。保留 journal、镜像身份和失败证据，修复供给后由兼容版本恢复。

## 观测查询与导出

Grafana 仅对管理员开放；蓝队使用按 Assignment 授权的观测工作区。在线 stream 查询使用时间范围和不透明游标，每段最长 24 小时。查询结束不证明规范归档无丢失；授权与完整性规则见[观测与存储](observation.md)与[证据导出](evidence-export.md)。

```sh
python3 scripts/observation_export.py \
  --base-url https://your-platform.example \
  --assignment assign-example \
  --token-file /private/path/to/read-token \
  --output /private/path/to/export
```

完整导出读取 committed manifest；每块收到 checkpoint 后才确认，`complete=true` 才表示快照完成。凭据须由当前环境的授权页面生成，不能使用队伍登录 token。重置后重新申请凭据，保留已校验的下载内容用于续传。

### 已归档比赛取证包

Campaign 已归档且所有 Assignment 清理完成后，管理员可创建后台导出任务，生成含比赛配置、席位、成绩、事件、重置记录和各代规范观测的不可变 ZIP；证据缺失、截断或校验失败时任务失败。

```sh
python3 scripts/archive_export.py \
  --base-url https://your-platform.example \
  --export-id TASK_UUID \
  --token-file /private/path/to/export-token \
  --output /private/path/to/campaign-export.zip
```

工具支持 Range 续传并校验整包 SHA-256。凭据过期时重新签发并保留 `.part`；包内 manifest 记录每项摘要。取证包不含 token 原文或运行私钥，但仍是受访问控制的证据。

## 备份与恢复

完整离线备份须覆盖比赛与 Sysbox 两个数据库、Sysbox home、`sysbox-security` 签名密钥及私有配置、`sysbox-agent` 身份/session、`sysbox-host` journal、规范归档及 ownership、消费者游标/状态、取证 ZIP、服务身份与配置。宿主 socket 是运行态，不归档；恢复时重建 `root:32000`、`0750` 的 `sysbox-socket` 目录，由 supervisor 重新创建 socket。

先停止**所选实例**的非数据库写入者，再执行：

```sh
./sysfield state backup --env-file /absolute/path/to/instance.env --destination /absolute/private/new-backup
./sysfield state verify --source /absolute/private/new-backup
```

备份工具兼容旧控制器/exporter 标签；同一角色出现多个候选时拒绝继续。`make backup-db` 只导出比赛数据库，不是完整恢复包；备份中的凭据与其他私有状态同等保护。

恢复到独立实例，保持匹配的配置、镜像和 journal；验证身份、席位、历史、规范归档及消费者状态，再验证新操作。新数据目录或空卷不能替代旧状态，不能把克隆租约接回生产数据面。

## 账号、邀请与服务凭据

账号资格与比赛资格是两道门槛。密码注册可等待审批或核销管理员签发的单次邀请码；首次加入比赛另需比赛码。账号状态、会话与权限规则见[比赛模型](competition.md#账号与报名)。

### 多选队伍导出激活链接

在比赛队伍页勾选未激活队伍，支持当前页或全部筛选结果；选中数量包含其他分页和筛选前的选择，可用“清空选择”重置。每批最多 500 队。确认后平台重新签发所选队伍邀请，旧的未使用邀请失效；CSV 只包含本次成功签发的队伍，页面显示跳过数量和原因。

后端在事务中重新检查激活状态：已激活、未批准或已有登录凭据的队伍跳过，未选队伍不受影响；不属于本场的 ID 会使整批失败。邀请最多有效 24 小时，不晚于比赛结束。此功能不保存可重复下载的文件，也不自动重试写请求；响应丢失时先核对状态，再次确认会重新签发并使上一批链接失效。CSV 含邀请凭据，通过受保护渠道分发。

### 分析服务与 B 榜

管理员在“服务凭据”选择比赛后签发只读分析、B 榜发布或明确的组合权限；全局凭据仅由超级管理员管理。凭据只显示一次；轮换先签发并部署新凭据，再撤销旧凭据。比赛只读分析包含本场保留的历史、退休和 admin-only 遥测，不改变普通蓝队权限。

启用 B 榜时，在比赛成绩页配置稳定的发布服务身份和接收截止时间（不得早于比赛结束）。外部发布方读取目录与证据，计算环境默认或指定 objective 的最终比例后 POST 指令；平台不计算告警数量或阈值。规则：

- 请求必须携带 `deduction_basis_points`，即使比例为 0；
- 省略 `objective_key` 设置环境默认比例；提供它设置单目标覆盖；
- `use_environment_default=true` 且比例为 0 时，该 objective 恢复继承环境默认值；
- 环境和每个 objective 的版本分别递增；重试使用同一个 `request_id` 和 payload；
- 多个检测器在外部合并，由一个权威发布方发送最终比例。

迁移 035 创建 B 配置、指令历史及派生结果，036 增加 objective 比例和独立版本；按正常备份/升级流程执行，不改历史迁移。当前只完成本地数据库、接口与浏览器验证；真实分析模块、生产吞吐和实机数据链路仍需独立验收。

## 相关指南

- 验证分层、真实数据面规则与清理：见[测试与验收](testing.md)。
- 独立观测盘、封存与压缩：见[观测与存储](observation.md)。
- worker、放置、网关与子网库存：见[多宿主运行](distributed-runtime.md)。
- 安装、配置、升级、迁移与私有输入：见[部署与配置](deployment.md)。
