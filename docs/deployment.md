# 部署与配置

三台服务器（1 台控制平面 + 2 台 Sysbox worker）的准备、登记、导入与开赛顺序见[三机部署](guide/three-server-deployment.md)；本页仍是配置、升级与兼容性的权威说明。

## 部署目录

仓库把平台运行、可选能力、独立基础设施、工具和测试分开保存。`deploy/compose.yaml`
仍是平台的唯一基础 Compose 入口；其余目录不会被默认启动。

| 目录 | 用途 | 默认状态 |
| --- | --- | --- |
| `compose.yaml`、`config/`、`images/`、`nginx/` | sysfield-match 平台、观测和入口 | 平台部署使用 |
| `worker/` | 远端 worker 宿主栈，见[多宿主运行](distributed-runtime.md#worker-宿主) | 仅 worker 宿主使用 |
| `detector/` | 检测服务与评分服务，每场比赛一套，见[检测 Docker 部署](../deploy/detector/README.md) | 独立启动，不属于基础 Compose |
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
| 入口宿主日志 | `/var/log/nginx/` | [Web 访问审计](#web-访问审计)的 JSON 日志；日志轮转由宿主的 logrotate 管理。 |

要点：

- **根分区小的主机，要在首次启动前**把 Docker 的 `data-root` 设到大盘（`/etc/docker/daemon.json` 的 `"data-root"`，重启 Docker 后生效），否则比赛数据库和 Loki 会写在根分区上。已有实例改 `data-root` 需要停服并迁移卷，按[运维指南](operations.md)的备份流程做，不要在比赛期间改。
- Prometheus 的保留期和大小上限由 `PROMETHEUS_RETENTION_TIME`、`PROMETHEUS_RETENTION_SIZE` 限制（缺省 15 天、5GB）。
- 把审计日志放到大盘：创建 `/data/sysfield/logs/nginx/`，属主与 nginx 日志属主一致，把示例里两处 `access_log` 路径改过去，并为该目录添加 logrotate；`nginx -t` 通过后 reload。示例默认仍用 `/var/log/nginx/`，因为那里已有宿主的轮转配置。
- `SYSFIELD_DATA_DIR` 一旦确定就不要改：已有的观测归档和 Sysbox 状态都在它下面，换目录等于换了一个空实例。

本指南负责准备实例和启动服务；发布、排障、备份与恢复见[运维指南](operations.md)。配置默认值以 [`.env.example`](../.env.example) 与 [`compose.yaml`](../deploy/compose.yaml) 为准。

## 部署前提

- 明确目标 Linux 宿主、Compose project、绝对数据目录、数据库卷及服务身份。已有实例不能只改 project 名来“迁移”。
- 安装 Docker 与支持本仓库 Compose 配置的插件；真实环境还需匹配的 Sysbox API/host-supervisor/agent 镜像。三者必须使用同一已验证版本。
- `access` 需要 WireGuard/TUN 与所需网络权限。宿主已有 VPN 或相同接口时先检查冲突；不要在共享主机上运行真实 E2E。
- 默认启用 `observe`，必须准备固定版本 Tetragon 镜像、内核采集能力及[独立观测盘](observation.md#观测磁盘安全门槛)。普通目录不能替代专用文件系统。
- 网络、Docker socket、宿主 PID 和特权挂载见 Compose 的 `x-sysfield-host-access`；这些服务不是普通无特权 Web 容器。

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

多 worker 形态下，纯控制面把 `PROFILES` 设为空：它不运行本机 Sysbox，也不运行本机 Tetragon；`gateway`、`loki`、`grafana` 不受 profile 控制，仍然启动。`observe` 在每台 worker 上启用，观测盘、链路令牌和控制面登记见[三机部署](guide/three-server-deployment.md#34-启用观测服务)与[跨 worker 观测](distributed-runtime.md#跨-worker-观测)。

修改配置后运行 `make config-check`。

Makefile 与 CLI 通过同一解析器读取配置，不将 dotenv 当作 shell/Make 代码执行。显式指定 `ENV_FILE`、`PROJECT` 或 `PROFILES` 时仍需满足实例身份校验。切换实例使用 `ENV_FILE=/absolute/path/to/instance.env`，不要仅改 project 名来迁移数据；旧实例转换与卷映射见[命名与兼容性](#命名与迁移)。

### 环境创建与就绪超时

基础 Compose 的 `SYSFIELD_APPLY_TTL` 默认由 `5m` 调整为 `25m`，为 WP portal 等
慢启动场景留出 Apply 收敛时间；`SYSFIELD_READY_TTL` 仍为 `30m`。这是所有使用该
Compose 默认值的 Assignment 的部署配置变化，不改变服务二进制自身的默认值。
已有实例显式设置的环境变量优先；调整后须重新创建 API 容器才能生效。慢启动的
健康检查仍需在上述窗口内结束；回滚时可显式设置 `SYSFIELD_APPLY_TTL=5m`。

## 新版 Sysbox 首次初始化

`sysbox-runtime-v1` 部署包含同版本 API、host-supervisor 和非 root agent。
仅 host-supervisor 持有 Docker socket、宿主网络权限、host 私钥与 canonical 数据库访问；
agent 使用 UID/GID 32000、只读根文件系统、清空 capabilities 和 no-new-privileges。
API 保留 issuer 私钥，agent 仅持自己的通信身份、session、公钥与宿主 socket。

新实例填写 `.env` 后执行（Python 需要 PyYAML；镜像不在本机时会按 `SYSBOX_IMAGE` 拉取，离线环境加 `NO_PULL=1`）：

```sh
make bootstrap
```

`make bootstrap` 依次执行 `./sysfield sysbox check`、准备签名配置、启动
`sysbox-api` 并等待健康、注册宿主身份、复核完成状态，最后构建并启动全栈、
检查入口健康。需要分步排查时用同一入口：

```sh
./sysfield sysbox check      # 只读；输出阶段、缺失项、冲突类别与允许动作
./sysfield sysbox prepare
make up SERVICE=sysbox-api   # 仅启动 API；等待其健康后再注册（需镜像已在本机）
./sysfield sysbox enroll
./sysfield sysbox check      # 核对完成状态；不会再次注册
make up
make health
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
先按原版本完成资源清理、离线备份并核对身份，再安排迁移。初始化后修改数据库、
Agent ID 或 provider 配置需同步私有配置，不能仅修改 `.env`。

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
make config-check
make up
make status
make health
```

`config-check` 只证明配置可解析；`health` 检查站点健康、会话入口和 readiness，不能代替每个观测源的实际 ready 状态。到管理端核对数据库、Sysbox、接入和观测状态，再组织比赛。

`make up` 会构建并启动所选栈及依赖。默认只运行一个比赛 API/控制器，以及本机的一套 Sysbox（多 worker 时每个 worker 各有一套，见[多宿主运行](distributed-runtime.md#worker-宿主)）；worker 数量改变并行度，不代表可启动多个控制器。

## 生产入口与可选组件

`images/web.Dockerfile` 仅构建比赛 UI，nginx 托管 `/` 并代理认证、API 和观测。不提供旧路径兼容跳转。公开网站与 Benchmark 由 sysevolve-project-page 独立发布，见[应用部署](#独立域名与应用入口)。公网入口应配置 HTTPS 与实际认证 origin，不改变已有实例身份或数据卷。

- VM 支持默认关闭，启用前阅读 [VM overlay](../deploy/optional/vm/README.md)，逐项验证匹配的 provider、镜像和制品。
- 观测压缩由 `archive` profile 显式启用，先阅读[存储维护](observation.md#本地压缩维护进程)。
- `tools/dsh` 是[独立工具](../deploy/tools/dsh/web/README.md)，其模型配置与主平台分开。
- `infrastructure/panabit` 是独立的[旁路审计基础设施](../deploy/infrastructure/panabit/README.md)，不随比赛生命周期启动或清理；20G 分区的存储约定见其[存储布局](../deploy/infrastructure/panabit/storage-layout.md)。

## 升级与回滚

数据库迁移追加且固定校验和。迁移 `019_match_aggregate.sql` 对迁移前数据库有空 Campaign 要求；含旧比赛的实例应保留兼容版本并按[发布与回滚](#发布与回滚)审计路径，不能删除业务行来强行通过。已完成该迁移的实例不因本次品牌或目录整理而重新建库。

已发布迁移的共同约束：升级前完整离线备份，在隔离数据库演练同一迁移；API、gateway 与前端使用同一版本；不要删除迁移或 journal 行来回退，恢复使用匹配版本与备份。

- `028_scenario_release.sql`：在现有比赛结束后升级，先验证迁移与接入清理；仅同步源代码不代表功能上线。前置检查与关闭语义见[赛题发布与解锁](competition.md#比赛结束后的验证与上线检查)。
- `029_unified_browser_auth.sql`：需要维护窗口；保留账号、队伍与成绩 ID，旧浏览器会话、旧队伍 token 和旧队伍主体 Agent 凭据失效；由管理员重新签发邀请。不要在活跃比赛执行。
- `030_submission_audit.sql`：新增提交审计与摘要索引，不重写旧成绩，也不能补出升级前未记录的失败提交；生产容量与保留范围见[并发提交与审计](scoring-and-audit.md#并发提交与审计)。

备份必须覆盖两个数据库、Sysbox home、规范观测归档及 ownership、消费者状态、取证包和服务身份。完整操作统一见[备份与恢复](operations.md#备份与恢复)。

### 发布与回滚

发布前记录源码提交、镜像 digest、数据库迁移状态、活动实例身份与未完成 journal。旧服务名升级先执行[服务名过渡要求](deployment.md#旧实例升级)，不能直接用默认 deploy 启动第二套控制器。只有兼容当前 schema 和持久状态的镜像才能回滚；禁止删除迁移行、重置游标或清空 journal 来运行旧二进制。

- `022_local_registration.sql` 引入密码账号和会话类型；不要回退到不能识别它们的程序。
- 动态赛题使用 `025_campaign_scenario_changes.sql`。曾独立应用其他编号草案的实例须单独审计，不能修改已发布校验和。
- 现行目录删除规则以所在分支实现为准；未进入 main 的 dev 行为或迁移不能当作 main 能力，也不能直接应用到 main 实例。

### 只读升级兼容预检

维护窗口内先运行只读预检，再决定是否替换镜像。它复用实例解析、只读 journal
诊断和迁移校验，不建立第二套 journal，不写数据库，也不启动、停止或修改运行资源：

```sh
python3 scripts/upgrade_precheck.py \
  --project YOUR_INSTANCE_PROJECT \
  --env-file /absolute/path/to/instance.env \
  --sysbox-url http://127.0.0.1:39876 \
  --target-declaration /absolute/private/sysbox-target-declaration.json \
  --backup /absolute/private/new-offline-backup \
  --evidence /absolute/private/upgrade-precheck.json
```

退出码 `0` 仅表示结论为 `compatible`，`1` 表示 `blocked`，`2` 表示 `unknown`
或工具错误。报告至少包含当前版本身份、目标不可变镜像身份、当前/目标协议与能力、
schema 与迁移校验状态、未完成操作摘要、证据采集时间和阻断原因。`compatible`
要求全部必需检查通过；任一未知即 `unknown`，不能当作升级许可。

兼容证据分两类：当前端点实际返回的 `/v1/capabilities`，以及目标版本随发布提供、
经契约测试验证的能力声明。旧端点结果不能证明目标版本支持某能力；目标声明缺失、
无法解析或镜像身份不可验证时报告 `unknown`。当前只有一个 Sysbox 镜像时，
`SYSBOX_IMAGE` 若是 tag，可用 `--observed-images` 提供只读的
`docker image inspect` 摘要（`api`、`host_supervisor`、`agent`）；三者必须指向
同一不可变镜像。结构化规则在
[`services/match/api/sysbox-runtime-compat.v1.json`](../services/match/api/sysbox-runtime-compat.v1.json)，
Go 启动准入测试、OpenAPI 能力 schema 与预检脚本共同受其约束。目标版本随发布提供
的声明至少包含以下字段，其中镜像必须写成不可变 digest：

```json
{
  "declaration_version": "sysfield.sysbox-target-declaration.v1",
  "release": "<target release id>",
  "protocol": "sysbox-runtime-v1",
  "capabilities": {
    "durable_apply": true, "keyed_destroy": true, "cleanup_inspection": true,
    "single_api_execution": true, "claim_replay": true,
    "cleanup_receipt_protocol": 1, "run_error_protocol": 1
  },
  "images": {
    "api": "sha256:0000000000000000000000000000000000000000000000000000000000000000",
    "host_supervisor": "sha256:0000000000000000000000000000000000000000000000000000000000000000",
    "agent": "sha256:0000000000000000000000000000000000000000000000000000000000000000"
  },
  "unfinished_operations": {
    "in_progress": true, "uncertain_admission": true,
    "inputs_required": true, "cleanup_confirmation": true
  },
  "legacy_cleanup_receipts": {"compatible": true, "plan": "<verified compatibility handling>"},
  "recovery": {"backup_restore_compatible": true}
}
```

`unfinished_operations` 的四个核心键必须显式给出。可选的 `expired_unconfirmed`、
`confirmed_failed` 只有在目标版本具备经验证的继续处理方案时才设为 `true`；
`blocked` 与 `unknown` 永不视为可自动继续，始终阻断。

阻断项包括：实例/数据根/数据库归属不一致、执行组件镜像不一致或不可验证、
目标协议或必需能力不满足、已发布迁移校验和不一致或目标不认识当前 schema、
未完成操作无法由目标版本明确继续、旧 Destroy 缺少目标所需回执且没有经验证的
兼容方案、恢复准备证据不完整。`--backup` 会用现有 manifest 校验器只读核验；
没有备份或目标未声明恢复兼容性时报告 `unknown`。

报告绑定实例、目标声明摘要和一次观测快照，并带 `collected_at`、`valid_until`
与默认 300 秒的 `max_age_seconds`。`--verify-evidence` 可在之后重新校验：

```sh
python3 scripts/upgrade_precheck.py --project YOUR_INSTANCE_PROJECT \
  --env-file /absolute/path/to/instance.env --sysbox-url http://127.0.0.1:39876 \
  --verify-evidence /absolute/private/upgrade-precheck.json
```

过期、快照不一致、实例或目标不匹配、或结论非 `compatible` 都返回无效。
第一期只支持维护窗口内升级：发现未知操作或旧回执缺口时阻断，不自动销毁资源、
不修改 journal、不伪造回执，也不能删除迁移或 journal 行来兼容旧二进制。
本预检不替代控制器启动时的能力准入，也不是长期升级许可；混合版本运行、
零停机、主备切换与自动数据修复不在本阶段承诺范围内。

### 显式可见性升级

赛题必须声明 `contestant_view` 与 `contestant_observation`。仓库文件更新只生成新 revision，不修改已发布记录。缺少字段的旧 revision 会在接入和读取时被拒绝；保持旧实例在兼容版本完成比赛，再发布显式策略 bundle。不能原地改写历史 revision、digest、Assignment 或 journal。

归档导出 gateway 的权限与现有取证 ZIP 属主属于恢复边界。新 ZIP 使用服务组 `10001` 和 `0440` 权限；升级保留已有文件的属主和校验和，不递归修改整个数据目录权限。

### 升级到独立 Sysbox 与失败收尾（迁移 037、038）

适用于从迁移 036 及更早的 sysfield、早于 `81d878f8` 的 Sysbox 升级；目标版本应不早于 Sysbox `c530cadc`。两者在同一个维护窗口内一起更换：新的控制面依赖 Sysbox 关闭失败的 Run 并在 Destroy 时清点宿主；只换一边时，失败的环境仍会卡住。

**前提：实例里没有任何拓扑。** 所有比赛已归档且 `assignment_cleanup=complete`，各 Sysbox 的 `GET /v1/topologies` 为空。原因在 Sysbox 一侧：

- 防火墙策略证据的键从 inode 改为命名空间生命期。新版本遇到旧格式的证据会拒绝操作并报告“需要验证迁移”，不提供自动迁移，所以带防火墙策略的旧拓扑升级后既不能继续使用也不能销毁。不要删除 `/var/lib/sysbox/policy-evidence` 来解锁。
- 升级前留下的未结创建动作没有记录 provider。未结的是节点或路由器时，Destroy 要求宿主上注册的全部节点 provider 都能清点；只运行 Docker 的宿主会因 libvirt 不可用而失败。

旧版本上已经卡住、无法销毁的拓扑不满足这个前提，也没有就地解法：保留该实例和证据，在新实例上继续比赛，另行安排清理。

步骤：

1. 记录源码提交、镜像 digest、迁移状态；离线备份；运行上面的只读预检，结论必须是 `compatible`。
2. 确认前提成立。任一 Sysbox 仍列出拓扑，或 `assignment_runtime_operations` 里有不在 `succeeded`、`handed_off` 的行，就停下。
3. 停止控制面与 Sysbox 的全部服务，更换两边的镜像。Sysbox 的 `sysbox` 与 `sysbox-netns` 必须来自同一镜像；宿主内核需要支持 netns cookie。
4. 启动。控制面启动时应用 037（放置记录）、038（释放的重试次数）与 039（失败类别）。不配置 `SYSFIELD_SYSBOX_WORKERS_JSON` 时，原有的那套 Sysbox 就是名为 `local` 的唯一 worker，无需其他改动。
5. 用一场测试比赛验证：开赛、环境就绪、重置一次、归档、清理完成。

升级后的行为变化：

- 释放失败的行会自动重试，`blocked` 的 apply 按失败处理，见[资源执行与诊断](operations.md#资源执行与诊断)。如果违反前提带着 `failed` 的释放行升级，控制器会在第一轮就重新提交它。
- 失败的 Apply 与 Destroy 立即结束，不再占用拓扑到租约到期。

回滚只在新版本尚未执行过任何 Run 时可行，并且要用升级前的离线备份恢复数据库。之后不能回滚：旧程序不能在迁移 038 之后的库上运行，旧 Sysbox 读不了带 `destroy:` 处置的动作日志，也不读取新格式的策略证据。

验证边界：恢复套件、offensive 全流程与多宿主正常路径在新实例上通过；**从旧版本到新版本的升级本身尚未在真实旧镜像上演练**，以上前提与步骤来自两侧代码和文档，上线前应在隔离实例上用实际旧镜像走一遍 `make release-rehearsal`。执行宿主的状态盘必须能在执行授权寿命（默认 30 秒）内完成写入；否则 worker 的 Sysbox API 会停顿到授权过期，Apply 被取消。Sysbox `c530cadc` 起，这类中断按失败重建，不再被判为赛题断言失败。历史验收结果见[变更记录](CHANGELOG.md)。

## 绑定 Assignment 的私有输入

最新 Sysbox host-supervisor 使用固定环境，旧 Agent 的自定义环境变量不应作为凭据通道。常规业务可将 HCL 引用改为 `secret://input/<name>`，由管理员在私有部署环境设置 `SYSFIELD_RUNTIME_INPUTS_JSON`：对象键为 assignment ID，值为 `{ "revision": "<完整 Sysbox sha256 revision>", "inputs": { "<名称>": "<私有值>" } }`。先发布、创建 assignment，再配置凭据，最后显式开场；明文不进入场景包或应用数据库。

绑定仅适用于指定 assignment 和不可变 revision；不能覆盖 `team_index` 或现有 flag 输入。首次准入与历史代际重放使用同一来源，全部值计入原有输入摘要。已接受操作未结束前移除或更换值会被摘要检查拒绝，不能用配置变更重放另一份秘密。配置错误不回显输入值。该入口是受信任部署配置，不是参赛者 API，也不向新场景自动授予旧凭据。

## 独立域名与应用入口

本仓库只构建比赛产品。公开社区网站与 Benchmark 由 `sysevolve-project-page` 独立发布。比赛前端直接使用独立域名根路径，不提供旧 `/match` 地址或兼容跳转。

### 路由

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
- `make health` 默认探测公开 origin；可显式指定 `WEB_URL` 进行本机诊断，此覆盖不改变认证来源。

删除旧部署文件中的 `SYSFIELD_PUBLIC_URL`、`OAUTH_REDIRECT_URL`、`GRAFANA_ROOT_URL`、`SYSFIELD_MATCH_WEB_IMAGE` 与 `PUBLIC_MATCH_ORIGIN`。它们不再参与配置。API 与网关共享 origin 校验；Grafana 上下文 cookie 的 Secure 属性和上游协议头由可信配置决定，不受客户端转发头影响。

### TLS 入口

[宿主 nginx 示例](../deploy/nginx/competition.conf.example) 将真实域名的 HTTPS 请求转发到本机 `127.0.0.1:39888`。配置实际证书后再启用，仓库不会自动申请证书或修改 DNS。示例保留原始请求路径、上传大小和流式读取超时，不记录认证与下载查询参数。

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
- 这是网络层的访问证据；flag 提交、重置请求和环境事件等业务审计仍以数据库里追加式的记录为准，见[评分与审计](scoring-and-audit.md)。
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

`make deploy` 继续只构建并更新 api/gateway/web，`SERVICE` 可缩小范围；`make up` 会构建并启动所选完整栈，`make restart` 仅重启现有进程。`make` 本身仍显示帮助，不会隐式部署。

本地调试或 CI 需要宿主制品时使用 `make build-binary`（全部 Go 命令输出到 `bin/`，可用 `BINARY_DIR` 更改）或 `make build-web`（输出到 `apps/match/dist`）。这些本地构建不读取实例配置；旧 `build-api` 入口移除。

```sh
make dev
make build-web
make deploy SERVICE=web ENV_FILE=/absolute/config/match.env
make status ENV_FILE=/absolute/config/match.env
make logs SERVICE=web ENV_FILE=/absolute/config/match.env
```

开发默认使用 `127.0.0.1:5173`，可通过 `DEV_HOST` 和 `MATCH_PORT` 修改。开发前端仍需后端，认证 origin 必须与浏览器实际开发入口匹配。

生产只有 `deploy/images/web.Dockerfile`、`SYSFIELD_WEB_IMAGE` 和主 Compose 入口。不再使用多应用 CLI、额外 match overlay 或另一套 Web 镜像变量。更新 Web 不改变实例 project、持久卷或数据库身份。完整实例准备见[部署指南](deployment.md)。

### 比赛 UI

比赛镜像直接构建 `apps/match/src` 内的基础组件与主题，不依赖共享包制品或相邻仓库。组件修改需进行前端回归。详见[前端指南](frontend.md)。

## 命名与迁移

当前仓库为 `git.pku.edu.cn/oslab/sysfield`。新入口、环境变量、浏览器状态、镜像构建和运行默认值均使用 sysfield；旧仓库历史记录不代表新安装指令。

### 当前名称

| 用途 | 当前入口 |
| --- | --- |
| CLI | `./sysfield`、`scripts/sysfield.py` |
| 比赛 API/控制器 | `sysfield-match`，Compose 服务 `api` |
| 能力网关 | `sysfield-gateway`，服务 `gateway` |
| 接入数据面 | `sysfield-access`，服务 `access` |
| 观测消费者 | `sysfield-observation-consumer`，服务 `observation-consumer` |
| worker 归档只读服务 | `sysfield-observation-reader`，worker 栈服务 `observation-reader`，见[跨 worker 观测](distributed-runtime.md#跨-worker-观测) |
| 本地压缩 | `sysfield-archive-worker`，服务 `archive-worker` |
| 配置 | `SYSFIELD_*`，新实例数据目录 `.sysfield/`、数据库默认 `sysfield` |
| 浏览器 | `sysfield_session`、`sysfield_oauth_flow`；主题 `sysfield_match_theme` |
| Go 模块 | 根 `git.pku.edu.cn/oslab/sysfield`，服务追加 `/services/match` |
| 契约与构建 | `services/match/api/sysfield.v1.yaml`、`deploy/images/sysfield.Dockerfile` |

前端 package 名称保持 `@sysfield/*`。比赛前端现在直接部署于独立域名根路径；旧 `/match` 路径已移除，不提供兼容跳转。认证和 API 路径仍为 `/auth/`、`/v1/`。现行部署见[比赛应用部署](#独立域名与应用入口)。

### 有意保留的历史兼容

- 已发布 SQL 内容和校验和、已发布赛题 bundle、镜像 digest、历史报告与观测原文不改写。一次性历史工具 `scripts/retire_legacy_demo.py` 的目标仍限定原 `cyberfield-demo`，不会随品牌更名指向其他实例。
- flag HMAC、接入包加密和比赛码加密的历史域字符串保持不变；改名不能使已存摘要和密文失效。
- 运行资源前缀 `cf-`、凭据前缀和接口 `cfwg0` 保持持久身份，不根据品牌重新分配网络或运行环境。
- 读取器接受旧 `process.cyberfield_node`，新源写 `process.sysfield_node`。双字段不一致时报错；新源清除输入中的两个保留字段后重新归属。
- 观测盘在新卷标不存在时，可验证旧 `.cyberfield-observation-volume`；新标识存在但错误时不能退回旧标识绕过检查。
- 外部 Sysbox 可报告 `sysfield-runtime-v1` 或旧 `cyberfield-runtime-v1`，两者均必须满足同一 durable Apply、Destroy、cleanup、single API 和 claim replay 能力门槛。不会自动更新外部 Sysbox。
- 旧 cookie 不再作为认证凭据；`sysfield_team_session` 不再签发或读取，访问会话入口时与旧 `sysfield_session` 一并清除，用户需要重新登录。旧主题偏好一次性迁入新键。
- 备份工具认识旧控制器/消费者标签和身份文件路径；默认启动拒绝 `CYBERFIELD_*`，避免静默忽略旧配置。

这些兼容点只用于读取既有状态，不是继续提供两套产品入口。旧 `.cyberfield/` 和备份目录仍被 Git/Docker 排除。

### 旧实例升级

升级前停止该实例全部写入者，使用旧兼容版本完成完整离线备份，记录 project、数据根、实际 Docker 卷、数据库身份、镜像 digest 和未完成 journal。不要同时运行两套控制器或 WireGuard，不使用 `down --volumes`。

在私有目录转换配置：

```sh
./sysfield migrate-config --source /private/legacy.env --output /private/sysfield.env
```

工具只创建权限 0600 的新文件，不覆盖源文件、不运行 Docker、不移动数据。它只改配置键，保留原有值与 project/data root；要求源文件明确提供绝对数据根，拒绝混用或重复的新旧键、冲突的实例选择器；含旧变量名的插值必须先人工解析确认，工具不会猜测或输出失效引用。

转换文件为旧默认部署补充数据库身份及四个改名卷的显式映射。**这只是旧默认布局的候选值**：若原实例用自定义卷名、数据库或仅在进程环境中提供配置，必须对照实际容器/备份修正后使用。其他未改名卷仍由原 project 解析；不能改 project 来迁移它们。

重新构建应用和固定版本 Tetragon 镜像，旧二进制不会读取 `SYSFIELD_*`。镜像标签、OIDC client ID、公开 URL 等配置值不由转换工具猜测或替换。部署时明确传入新配置，确认容器挂载的是原卷，而不是新建空库。保留原主密钥、WireGuard 私钥和两种服务身份文件。

恢复后核对数据库、历史成绩、旧接入包读取、归档读取、源 ready 与消费者游标，再进行隔离验收。旧登录会话需重新登录；不要为测试清零生产游标。Prometheus 使用新 `sysfield_*` 指标名，旧历史序列仍保留，但默认图表不拼接跨版本序列。

如希望物理数据库、卷和数据根也不含旧名，应另做离线导出/恢复到新实例，验证后切换；本次源码更名不自动改名或删除任何实际资源。回滚使用原配置、匹配镜像及完整备份，不重写迁移历史。
