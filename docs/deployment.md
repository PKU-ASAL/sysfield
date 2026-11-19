# 部署与配置

## 部署目录

仓库把平台运行、可选能力、独立基础设施、工具和测试分开保存。`deploy/compose.yaml`
仍是平台的唯一基础 Compose 入口；其余目录不会被默认启动。

| 目录 | 用途 | 默认状态 |
| --- | --- | --- |
| `compose.yaml`、`config/`、`images/`、`nginx/` | sysfield-match 平台、观测和入口 | 平台部署使用 |
| `worker/` | 远端 worker 宿主栈，见[多宿主运行](distributed-runtime.md#worker-宿主) | 仅 worker 宿主使用 |
| `optional/vm/` | 赛题 VM 的 Firecracker/libvirt Compose overlay | 关闭，显式选择 |
| `infrastructure/panabit/` | 独立的 Panabit 流量审计基础设施约定 | 独立部署 |
| `tools/dsh/` | dsh 工具容器及其技能 | 不属于控制面 |
| `test/soak/` | 隔离 soak 测试运行器镜像 | 仅测试 |

平台的持久运行数据、虚机磁盘、Panabit 安装介质和授权文件放在仓库外的明确路径；
不要把这些运行状态写入 `deploy/`。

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

首次部署还必须填写主密钥、WireGuard 私钥及控制凭据、数据库和 Grafana 密码；这些不由示例中的默认值代替。已有实例必须保留原 project、数据根与持久身份。

**本地认证：**设置 `SYSFIELD_AUTH_MODE=local`、匹配访问地址的 `SYSFIELD_AUTH_ORIGIN`，填写 `LOCAL_ADMIN_USERNAME` 和至少 16 字节的强密码 `LOCAL_ADMIN_PASSWORD`，并清空 `OAUTH_CLIENT_ID`。管理员初始化后可从部署环境移除初始密码，重启不会重置数据库中的账号。

**自助注册配置：**默认关闭。在实例 `.env` 中显式设置 `SYSFIELD_LOCAL_REGISTRATION_ENABLED=true` 可开启，设为 `false` 则关闭，通过 `make deploy SERVICE=api` 更新并重新创建 API 容器。仅重启进程不会加载 Compose 中变更的环境变量。无需为了切换该值重建 Web；首次发布应包含后端准入和前端入口改动，可以先更新后端、再更新前端，不要求同时切换。旧前端不会读取开关，后端关闭后仍会显示注册入口，直到用户提交才收到拒绝。前端从 `/auth/session` 读取开关，隐藏注册按钮并显示关闭提示，后端同时拒绝直接注册请求。切换 `true` / `false` 后按同样方式应用。已有显式配置 `true` 的实例仍保持开启，不会被默认值覆盖。非法值会阻止 API 启动。

该开关不限制已有账号登录、管理员初始化、CSV 创建队伍、队伍邀请激活或队伍 Token 登录，也不控制 OIDC 首次登录创建身份。管理员仍可签发平台注册邀请码，但关闭期间不能使用；恢复注册后，仍在有效期内且未核销的码可继续使用。

**OIDC 登录：**设置准确的 `SYSFIELD_AUTH_ORIGIN`，回调自动为该 origin 加 `/auth/oauth/callback`。保留 `SYSFIELD_AUTH_MODE=oidc`，按实际身份提供方填写 `OAUTH_*`。client ID、issuer、回调地址和授权字段必须匹配部署，不能直接沿用示例域名。

**服务组：**`access` 启用接入与本地执行 agent；`observe` 启用观测源及消费者；`archive` 额外启用本地压缩。压缩保留原始证据，不自动释放源配额。无观测的开发环境可设 `PROFILES=access`，显式空值只启用基础服务；减少配置不会自动停止已运行的其他服务组。

修改配置后运行 `make config-check`。

Makefile 与 CLI 通过同一解析器读取配置，不将 dotenv 当作 shell/Make 代码执行。显式指定 `ENV_FILE`、`PROJECT` 或 `PROFILES` 时仍需满足实例身份校验。切换实例使用 `ENV_FILE=/absolute/path/to/instance.env`，不要仅改 project 名来迁移数据；旧实例转换与卷映射见[命名与兼容性](#命名与迁移)。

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

## 升级约束

数据库迁移追加且固定校验和。迁移 `019_match_aggregate.sql` 对迁移前数据库有空 Campaign 要求；含旧比赛的实例应保留兼容版本并按[升级指南](operations.md#升级与回滚)审计路径，不能删除业务行来强行通过。已完成该迁移的实例不因本次品牌或目录整理而重新建库。

已发布迁移的共同约束：升级前完整离线备份，在隔离数据库演练同一迁移；API、gateway 与前端使用同一版本；不要删除迁移或 journal 行来回退，恢复使用匹配版本与备份。

- `028_scenario_release.sql`：在现有比赛结束后升级，先验证迁移与接入清理；仅同步源代码不代表功能上线。前置检查与关闭语义见[赛题发布与解锁](campaign.md#比赛结束后的验证与上线检查)。
- `029_unified_browser_auth.sql`：需要维护窗口；保留账号、队伍与成绩 ID，旧浏览器会话、旧队伍 token 和旧队伍主体 Agent 凭据失效；由管理员重新签发邀请。不要在活跃比赛执行。
- `030_submission_audit.sql`：新增提交审计与摘要索引，不重写旧成绩，也不能补出升级前未记录的失败提交；生产容量与保留范围见[并发提交与审计](scoring-and-audit.md#并发提交与审计)。

备份必须覆盖两个数据库、Sysbox home、规范观测归档及 ownership、消费者状态、取证包和服务身份。完整操作统一见[备份与恢复](operations.md#备份与恢复)。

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

容器内 nginx 的 `server_name _` 是内部入口，不需要写死公网域名。域名匹配和证书属于外层 TLS 入口。认证、API、观测与比赛 UI 始终同源，不新增跨域 cookie 或 CORS。

Web 默认仅监听回环地址。远程入口代理需要把 `SYSFIELD_WEB_HOST_ADDR` 设置为受控私网地址，并限制到可信代理的连接；不要为此公开内部 API、网关或数据库端口。

### 开发与发布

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
