# 运维指南

本文覆盖单实例部署、比赛运行、环境诊断、观测导出和恢复。

## 应用入口与发布范围

`deploy/images/web.Dockerfile` 打包 Astro 主站与比赛 UI。`/benchmark/` 和 `/en/benchmark/` 是主站静态页面，嵌入 `packages/benchmark/view`；`apps/benchmark` 只作开发预览，不复制进生产镜像。比赛 UI 仍挂载于 `/match/`，API 代理见 `deploy/nginx.conf`。主站是静态站，benchmark 当前未接入真实结果；两者无需会话。

前端发布前运行 `pnpm build`、`pnpm test:sites`，仅更新前端时使用已构建的 `CYBERFIELD_WEB_IMAGE` 并选择 `SERVICE=web`，无需重启数据库与控制器。保留上一镜像标识以便回滚。跨应用测试与内容维护见[前端指南](frontend.md)。

CLI 入口仍为 `./cyberfield`，保留旧环境变量和持久身份是兼容措施。下列命令默认使用 `.env` 中的实例；操作其他实例须显式提供对应环境文件，不能仅修改 project 名。

## 配置与部署

Makefile 与 CLI 使用同一实例解析器读取 `ENV_FILE`（默认 `.env`），不把 dotenv 文件作为 shell 或 Make 代码执行。`COMPOSE_PROJECT_NAME` 指定实例，`PROFILES=access observe` 默认启用接入与观测；`make PROJECT=... PROFILES=...` 仍可显式覆盖，实例身份冲突会被拒绝。`PROFILES=` 显式表示不启用可选层。

`make config-check` 只验证 Compose 配置，不证明观测源已就绪。启用 observe 前，必须准备 `CYBERFIELD_TETRAGON_IMAGE` 指定的规范源镜像，并将专用文件系统挂载到 `$CYBERFIELD_DATA_DIR/campaigns`；卷标文件内容须与 `CYBERFIELD_OBS_VOLUME_ID` 一致。仅填写卷标变量不会创建磁盘或挂载，也不会绕过系统盘保护。


从 `.env.example` 创建受保护的 `.env`，配置数据根、Compose project、主密钥、两个数据库、Sysbox、WireGuard、认证模式、Tetragon、Loki、Grafana 和 Prometheus。

本地认证模式首次启动需要 `LOCAL_ADMIN_USERNAME` 和 `LOCAL_ADMIN_PASSWORD`。管理员写入数据库后，应从部署环境移除初始密码。

`POST /auth/local/password` 修改本地密码账号（含 bootstrap 管理员）的密码。当前密码错误返回 400，保留当前会话；会话无效返回 401。修改成功返回 204，并清除原会话。

```sh
./cyberfield config-check --env-file .env
./cyberfield up --env-file .env
./cyberfield health
./cyberfield status --env-file .env
```

更新应用服务：

```sh
./cyberfield deploy --env-file .env
```

发布前确认源码提交、镜像 digest、迁移状态和未完成资源 journal。控制器和 Sysbox API 各运行一个实例。

本版本的 `019_match_aggregate.sql` 要求比赛数据库中没有 Campaign；因此升级到本版本要使用全新比赛数据库和实例数据根。旧实例若仍有比赛记录，应保持在兼容版本上读取或先做离线备份；不要删除迁移、journal 或比赛行来强行通过迁移。本版本不导入旧比赛历史。

平台独立的“赛题列表”管理全局版本。比赛“赛题与环境 → 赛题”页在待开赛和进行中均支持导入、或从全场移除赛题，至少保留一道。Offensive 导入可选择现有 Match；Adversarial 导入只加入比赛赛题，再到对局页为指定 Match 添加。任一队伍仍活跃、重置或暂停中时会拒绝移除，提示阻塞对局和环境。全部休眠后可选择保留成绩或不计成绩。移除后选手不能再查看该题及其观测，管理端仍可查看历史；审计数据始终保留。等待后台清理完成后可重新导入。Offensive 在导入时选择“恢复进度和成绩”或“重新开始”；Adversarial 在向原对局添加该题时选择。新环境由选手主动激活。

## 比赛运行

```sh
./cyberfield scenario import --dir ./my-scenario
./cyberfield campaign up -f campaigns/my-offensive.yaml
./cyberfield campaign status -f campaigns/my-offensive.yaml
./cyberfield campaign down -f campaigns/my-offensive.yaml
```

重置申请或审批被拒绝时，响应的 `code` 区分未开赛、已结束、环境休眠、禁用选手申请、次数用尽、冷却中和已有申请等原因。管理员直接发起重置仍不受选手次数和冷却限制；审批选手申请时仍检查选手额度。接口的 `error` 直接返回具体中文原因，前端不再维护英文错误或原因码到文案的映射。

Offensive 建队时创建一个 Match 和全部题目环境；比赛开放后红队首次登录激活环境。管理员在 Match 页管理观察者，在环境页管理具体 Assignment 的启动、停止和重置。

Adversarial 在对局页选择固定红蓝席位和初始赛题。每组红蓝配对只创建一个 Match；已有对局通过“添加赛题”追加比赛中已有的赛题。固定席位不再改变，赛题页的“从比赛移除”作用于全部对局；蓝队观测权限覆盖该 Match 当前未移除的环境。

归档保留成绩、事件和观测。`assignment_cleanup=complete` 表示对应环境、接入和拓扑已释放。

## 资源执行与诊断

Web Nginx 通过 Docker 内置 DNS `127.0.0.11` 在请求时解析 API 和能力网关，上游容器更换地址后，后续请求自动重新解析。

资源执行使用持久 journal。Apply 固定 revision、输入摘要、key 和 deadline；未知受理复用原 payload。Destroy 只有在运行完成且权威库存为空时才结束。

```sh
python3 scripts/runtime_recovery.py \
  --project cyberfield \
  --env-file /absolute/path/to/instance.env \
  --sysbox-url http://127.0.0.1:39876 \
  --limit 10 \
  --evidence /absolute/private/runtime-evidence.json
```

退出码 0 表示检查完成；2 表示存在未知、变化或不完整证据。修复供给后使用同一兼容版本恢复，保留 journal 和资源所有权。

## 观测查询与导出

Grafana Explore 提供 Loki 在线查询。蓝席 API：

```text
GET /v1/assignments/{assignment_id}/observations/stream
```

支持纳秒 `start`、`end`，时间范围最长 24 小时；使用不透明 cursor 继续分页。

完整取证使用：

```text
GET /v1/assignments/{assignment_id}/observations/export
```

导出按归档 manifest 读取。每个 NDJSON chunk 收到 `type=checkpoint` 后才确认，`complete=true` 才表示整个快照完成。

```sh
python3 scripts/observation_export.py \
  --base-url https://your-platform.example \
  --assignment assign-example \
  --token-file /private/path/to/read-token \
  --output /private/path/to/export
```

管理员从日志分析选择 Match 打开 Grafana Explore；Grafana 仅对平台管理员开放，帐号仍为 Viewer，网关阻止写入和非管理员访问。禁用 Grafana 查询历史自动保存以避免只读网关的 405 提示；不影响 Loki 日志、规范归档或采集。蓝队通过观测工作区查询当前授权的 Assignment。归档导出下展开“命令行导出”，下载工具和只读 API 凭据，再执行页面按站点、Assignment 和 Generation 生成的完整命令。工具逐块校验及断点续传，不使用队伍登录 Token；环境重置后需要重新创建凭据。

### 已归档比赛取证包

只有 Campaign 已归档且全部 Assignment 的 `assignment_cleanup=complete` 时，管理员才能在比赛列表选择“导出归档”。关闭再打开弹窗会恢复已有任务；同场未失败的任务不会重复生成，失败后可以重试。后台任务生成不可变 ZIP，包含比赛配置、Match 与席位、Assignment、成绩、生命周期事件、重置记录，以及每个 generation 的规范观测原始 manifest 和 segment。任务的 `ready` 状态同时提供 ZIP 字节数与 SHA-256；缺失、截断或不合法的观测会使任务失败。

任务完成后，在管理端生成有效期 10 分钟、仅用于该任务的下载凭据，并保存到私有文件。CLI 支持 HTTP Range 续传，完整下载后按响应 ETag 校验整包 SHA-256：

```sh
python3 scripts/archive_export.py \
  --base-url https://your-platform.example \
  --export-id <任务 UUID> \
  --token-file /private/path/to/export-token \
  --output /private/path/to/campaign-export.zip
```

中断后再次执行同一命令；凭据过期时在管理端重新生成，保留 `.part` 文件即可续传。ZIP 内 `manifest.json` 列出每个条目的字节数和 SHA-256。导出包不包含 token 原文、WireGuard 私钥或数据库凭据。

## 备份与恢复

离线备份兼容更名前后的控制器与 process-exporter 服务标签；同一角色出现两个容器时拒绝继续，避免遗漏状态或选择错误实例。一次性数据库测试使用独立的 `TEST_PROJECT_PREFIX`，不要求生产 `.env`。

完整离线备份同时包含 CyberField 和 Sysbox PostgreSQL、`campaigns/` 观测归档与 ownership、`observation-consumers/` 状态、`exports/` 已完成取证包、Sysbox home、服务身份和配置。先停止所选实例所有非数据库写入服务，再对明确归属的实例运行：

```sh
./cyberfield state backup --project cyberfield --env-file /absolute/path/to/instance.env --destination /absolute/private/new-backup
./cyberfield state verify --source /absolute/private/new-backup
```

`make backup-db BACKUP_DIR=/private/backup` 只导出 CyberField 平台 PostgreSQL，不是完整实例备份。备份含受保护身份，必须保存在私有目录；校验通过后仍需独立实例恢复演练。

恢复使用独立实例。导入数据库、Sysbox home、观测归档和服务身份后，验证比赛、席位、成绩、观测和接入。

## 验证

```sh
make build
make check
(cd services/match && go test ./... -count=1)
make test-db
python3 -m pytest tests/python tests/e2e/unit -q
pnpm --filter @sysfield/match test:browser
```

真实 Docker、Sysbox、WireGuard 和 Tetragon E2E 在隔离且空闲的专用主机上串行运行。

## 显式可见性升级

新版本不再支持缺省或 `legacy` 场景可见性。升级前检查数据库中仍被比赛引用的 revision 是否声明 `contestant_view` 和 `contestant_observation`。仓库 metadata 更新只产生新 revision，不会修改已发布记录。缺少字段的旧 revision 在接入和读取时拒绝服务；应保持旧实例在兼容版本上完成比赛，再重新发布显式策略 bundle 并创建新比赛。禁止原地修改历史 revision、digest、Assignment 或 journal。历史取证包的管理员导出与此场景策略独立。

归档导出 worker 的 gateway 以 `0:10001` 运行，丢弃全部 capability；新 ZIP 使用下载服务组 `10001` 和 `0440` 权限，无需 `CAP_CHOWN`。升级保留已有已完成 ZIP 的所有者和校验和，不递归修改实例目录权限。

## 注册和发码

用户在登录页选择“注册新账号”。用户名为 2–32 位小写字母、数字、下划线或短横线，以字母开头；密码为 16–1024 字节。未填平台注册邀请码时等待管理员在“用户管理 → 账户审批”批准。管理员可在同页签发 24 小时有效的单次注册邀请码，原文仅返回一次；这不会替用户加入比赛。登录后首次加入比赛仍需管理员提供的比赛码。

OIDC 仅接入受信任提供方；首次建户自动批准，旧 pending 用户仍需管理员批准，暂停不会因重新登录解除。用户名/密码注册在 OIDC 部署中同样可用，独立于学校身份。修改密码入口对密码登录用户展示，成功后需重新登录。

迁移 `022_local_registration.sql` 追加普通账号、邀请码和注册审计表，保留现有 bootstrap 凭据及已发布迁移校验和。升级后不要用不识别新会话类型的旧程序连接该数据库。

## 观测磁盘安全门槛

启用 observe 前，将专用持久文件系统直接挂载到 `${CYBERFIELD_DATA_DIR}/campaigns`（必须是宿主机 mountinfo 中的精确挂载点）。文件系统必须不同于宿主根设备，不能是 tmpfs、ramfs 或 overlay，且可写。不要以普通目录或同系统盘 bind mount 替代。容器内 bind mount 本身不构成独立磁盘证据。

由运维在确认实例归属和真实挂载后，在该挂载根创建 `.cyberfield-observation-volume` 文件，内容为自行选定的卷标识，同时配置同值 `CYBERFIELD_OBS_VOLUME_ID`。标识不是密码；传感器不会自动创建标记，以免掩盖挂载缺失。原路径下已有数据时，先停源和写入者、做离线备份并迁移校验，再挂载和恢复；不能把空盘直接覆盖仍有证据的目录。归档、ownership 与两个消费者状态继续纳入完整备份。

传感器启动核对宿主 `/proc/1/mountinfo`、设备号、读写标志和卷标识，再执行小型写入/sync 探针。运行中每 5 秒后台复核，超过 15 秒无新容量证据 readiness 失败。预队列过滤仍不做任何文件系统 I/O。运行时挂载变化有采样检测窗口，并非跨系统原子保证。

默认 `CYBERFIELD_OBS_MAX_BYTES=8589934592`（8 GiB）仍是累计 JSONL 配额；`CYBERFIELD_OBS_MIN_FREE_BYTES=134217728`（128 MiB）是剩余空间/配额告警阈值，不自动删除文件。低于阈值但仍可写时报告 `archive_near_capacity`；挂载失效、只读、配额或空间耗尽时停止源并保留已有证据。磁盘上其他文件也占用空间，因此同时查看文件系统可用字节和归档配额。

内部 Tetragon `:2113/health` 提供 ready、reason 和容量快照；`/metrics` 增加文件系统总量、free/available、采样时间、最近增长率与有正增长样本时的预计耗尽秒数。reason 包括 `archive_mount_missing`、`archive_marker_invalid`、`archive_read_only`、`archive_not_writable`、`archive_storage_unavailable`、`archive_capacity_stale`、`archive_near_capacity`、`archive_quota_exhausted` 和 `source_unready`。没有样本时不伪造预计时间。消费者仍转发源 `/metrics`，源不可达时 capture_available 为 0。

这不是完整 retention：已具备已关闭段封存和可选本地压缩 worker，但尚无 S3 上传、自动回收或容量管理页面。24 小时故障缓冲、48 小时缓存和 180 天远端保留仅为待测量确认的目标。容量至少按实测峰值 JSONL 增长率乘故障时长，加 staging、其他文件和安全余量规划；同时提高独立盘容量和配置配额，否则大盘仍会在 8 GiB 停写。继续读取 Tetragon 实际 loss counters；健康或低积压不能证明事件无丢失。

必须重建并部署包含新 canonical packages 的 pinned Tetragon 镜像，旧镜像不会执行此预检。真实磁盘故障和恢复演练应在空闲隔离宿主串行进行；本阶段不会自动迁移或清理生产证据。

### 本地 segment 封存基础接口

canonical writer 提供显式 `Seal(topology, sequence)` 操作，生成 `seal-<sequence>.json` 侧车，记录 topology、sequence、逻辑长度、事件数、SHA-256 和封存时间。仅持有源归档独占权的 writer 可执行；在线消费者不得单独实例化 writer 来封存。已关闭段由源后台周期封存；历史迁移 CLI 尚未提供。

封存先关闭当前句柄，后续追加进入新 sequence；哈希与侧车发布不持有 append mutex。侧车原子发布并同步目录，重复调用验证一致性后返回原记录。失败保留源文件，不删除未提交尾部；有额外尾部或截断时拒绝封存。v1 manifest 和 event ID 不改写，旧导出快照继续绑定原字节前缀。

导出读已有封存的 segment 时验证其完整摘要，再按请求的逻辑前缀暴露字节。未封存 JSONL 继续按原 committed watermark 读取；它不具备新增的全段校验和保证。当前校验会读取整个封存段，后续压缩索引和缓存应单独测量优化。文件仍须由唯一源维护，不支持外部进程在读取期间原地改写证据；封存侧车并非对恶意磁盘写入者的签名认证。没有开启压缩、远端恢复或本地回收。

### 观测维护队列与 catalog

`observation_segment_catalog` 记录 topology、sequence、源文件、逻辑字节数、事件数、SHA-256 和发布状态；`observation_maintenance_tasks` 以 `(topology, sequence, operation)` 幂等。`seal`、`compress`、`upload`、`verify`、`reclaim` 任务由 PostgreSQL `SKIP LOCKED` 领取，lease 过期后可被其他 worker 重放；attempt、错误和下一次尝试时间持久化。完成和失败必须带本次 claim 返回的随机 lease token；worker 名称仅作诊断，旧执行结果不能覆盖新 claim。可选 archive worker 消费 compress 任务；远端上传与回收仍未启用。

当前 Store 注册 sealed catalog，并在有效 compress claim 内原子推进到 compressed；更后续状态尚未开放，不能回退已验证的 `uploaded_verified`、`reclaimable` 或 `reclaimed` 表示。数据库 task 不代表文件已存在或证据已完整；本地 compressed 需要源文件、seal 和压缩副本验证，未来 uploaded_verified/reclaimable 还需远端校验和恢复探针。维护队列故障不会阻塞 Tetragon canonical append。

### 压缩表示基础接口

压缩只消费已封存且摘要验证通过的 segment，在独立维护目录生成 `events-<sequence>-<sha256>.zst` 和 JSON 索引；canonical JSONL 与 seal 侧车永远保留。每个不超过 1 MiB 的逻辑 block 是独立 zstd frame，索引记录逻辑/物理偏移和 block 摘要，读取可以从任意逻辑 offset 开始。临时文件、fsync、校验和和 no-overwrite 发布全部完成后才返回 representation。

可选 archive worker 调度该接口；导出 reader 默认选本地 JSONL，可显式配置已验证压缩读取；不删除源文件。压缩输出目录必须与 canonical archive 分离；取消、截断、摘要不匹配和已存在的冲突对象都会保留源并报错。完整读取会验证所有 frame 和逻辑 SHA-256，后续再按实际 workload 评估缓存和远端 Range 读取。固定 zstd 依赖只属于维护适配器，不进入 pinned Tetragon source tree。

### 本地压缩维护进程

`cyberfield-archive` 通过显式 `archive` profile 启用，默认 profile 集合不包含它。启用前先升级数据库（追加迁移 `024_observation_compression.sql`）、后端镜像和 pinned Tetragon 镜像，再选择 `--profiles access observe archive`。本阶段不执行远端上传或本地源回收。

Tetragon 在取得源独占锁后每分钟扫描已关闭的 segment，按原 manifest 封存；仍打开的活动段保持不动，轮转、句柄淘汰或传感器重启后才进入封存。后台哈希不持有 append mutex，数据库不可用不影响源。`cyberfield_observation_seal_failed` 报告最近一轮封存失败；失败段保留并在后续扫描重试。

维护进程只读挂载 `campaigns`，输出到 `observation-consumers/archive/<topology>`，包含在既有全实例备份范围内。它验证 committed manifest、seal 和源摘要后，在数据库事务中登记 catalog 与 compress intent。任务持固定五分钟租约；已有压缩文件在重试时重新验证。只有本次有效 token 能在一个事务内登记本地表示、推进 `sealed → compressed` 并完成任务。崩溃留下的任务会在租约过期后重新领取；原始证据不会删除。

当前每个实例仅运行一个本地压缩进程，输出目录使用独占锁。`CYBERFIELD_ARCHIVE_WORK_MAX_BYTES` 默认 8 GiB，包括已完成副本和 staging；每个新任务预留最多两倍逻辑长度加 16 MiB 元数据，并核对文件系统可用空间。失败临时文件正常退出时清理；重启取得维护目录独占锁后，仅清理带数字生成后缀的 `.compress-*` / `.compress-meta-*` 临时文件并同步目录。已发布副本、未知文件和 canonical 原件保留。不要手动清空维护目录或调大源配额来掩盖磁盘耗尽。

压缩当前增加磁盘副本，不减少 canonical JSONL 的配额占用；源满仍会停写。导出默认读取原始 JSONL，可启用已验证本地压缩读取；远端自动切换尚未启用。扫描在段间检查上下文期限，但单段同步校验或阻塞磁盘 I/O 可能超出名义时限；扫描进度在进程内续接，坏段逐段报告并继续后续段，完成一轮后重试失败段。重启重新扫描。已完成任务的派生副本缺失时重新入队再验证；损坏副本报错保留，需人工调查。大规模归档扫描和性能仍需隔离负载演练。worker 日志仅记录 `discovery_failed`/`compression_failed` 原因类别，不记录凭据或事件原文。

### 启用已验证压缩读取

确认 archive worker 已产生有效本地副本后，可设置 `CYBERFIELD_OBS_COMPRESSED_ROOT=/data/archive` 并更新 gateway、cyberfield-obs 和 process-exporter。三者只读挂载维护目录，Tetragon 不加载压缩依赖。配置留空时保持 JSONL 读取。

配置启用后，读取器只在 canonical seal 和压缩索引均已发布时选择压缩表示。源 manifest 仍决定 sequence、文件名和 committed byte prefix；seal 验证全段摘要，旧导出快照不扩展到新尾部。已发布压缩索引存在但数据缺失、截断或摘要不匹配时显式报错，不静默降级。尚未发布压缩索引时继续读取 canonical JSONL。

NDJSON 导出和管理员 ZIP 可从有效压缩副本重建原始字节，ZIP 中仍使用原 JSONL 条目名、manifest 与逐条目摘要。两者的授权和续传 checkpoint 不变。进程消费者仍原子保存状态和逻辑 offset；Loki 仍需源 JSONL 文件的元数据，以保留缺少事件时间时的稳定重放时间戳，所以这项功能不授权删除源。生产 cursor 不得为验证而清零。

需要输出字节时打开压缩表示并验证全段逻辑 SHA-256；导出续传中的历史段及进程消费者已读完段只做索引/长度检查，不重复解压历史数据，也不把该检查视为重新验证内容完整性。单 reader 缓存最多一个 1 MiB 解压帧以避免逐行重复解压。不是跨请求共享缓存，也没有远端恢复或自动回收。本轮验证使用临时归档和临时 PostgreSQL；正式开启前仍需隔离环境验证性能与恢复。

### 远端保全接口（暂不启用）

按当前实施范围，远端保全仅定义 `services/match/internal/app/observationarchive.RemoteEvidenceStore`，没有 S3 适配器、SDK、端点、凭据配置或网络请求。现有 worker 不调用远端接口，catalog 不会因此进入 `uploaded_verified`，也不允许删除本地证据。

接口分为 `PutVerified`（幂等上传并验证远端内容）、`Verify`（重新验证完整长度和 SHA-256）、`OpenRange`（绑定已验证版本读取物理字节范围）。未来实现须验证实际远端字节或对象存储权威 SHA-256；HTTP 成功、HEAD 元数据、上传者自填 checksum 和 ETag 均不能单独证明完整性。流中断、短读、对象缺失和版本改变必须报错，只有完整收到所请求字节后才能确认读取；单个范围不能代替全对象校验。

对象描述区分原 JSONL 的 logical SHA-256 与上传压缩数据/索引/seal 的 physical SHA-256。对象 key 根据受信任的 instance、topology、sequence、对象类型及摘要确定，不接受客户端路径或 URL，不从 topology 推导 Match 授权。桶、endpoint 和认证属于未来适配器配置，不混入 catalog 或事件数据。

一个 segment 的远端包至少含压缩数据、frame 索引和 seal；三个对象须绑定同一逻辑身份。完整归档还依赖 canonical manifest 前缀和 ownership 等元数据，后续需另行实现上传发布与恢复探针。接口返回某个对象已验证，不代表整包可恢复，也不授权 local reclamation。当前内存 fake 仅验证契约示例；真实对象存储联调、故障演练和容量策略均延期。

## 整体验收状态（2026-10-16）

累计改动已完成代码 review、API/数据库/浏览器和 disposable PostgreSQL 验证。管理员概况页新增观测健康卡片，显示 source readiness/reason、freshness、归档占用/配额、文件系统可用空间、seal 失败、压缩积压/失败及 catalog 计数；它不把 503、空任务或 Loki 存在误判成健康或无丢失。

当前主机不能做真实验收：存在 `cyberfield-demo`、多组运行中的 Sysbox assignment、WireGuard 数据面和其他容器；没有提供独立空闲主机或 verified `SYSBOX_IMAGE`。按照贡献指南，未停止、清理或复用这些实例。真实账号→报名→配对→环境、Tetragon→seal→压缩→读取及重启/磁盘故障演练必须在另一台空闲隔离主机串行执行，并记录实例归属、镜像 digest、实际 loss counters、capacity 和恢复结果。remote store 仍是接口，local reclamation 仍关闭。

PR #109 的动态赛题迁移使用 `025_campaign_scenario_changes.sql`，避免与已发布 022–024 冲突。通过已验证的升级链迁移，禁止改写旧迁移校验和；开发分支曾单独应用原 022 场景迁移的实例需另行审计升级路径，不删除迁移记录强行升级。


### 管理员单环境暂停、恢复与归档

环境管理每行的更多操作支持“暂停环境”“恢复环境”和“归档并回收环境”。目标为唯一 Assignment，不改变比赛赛题目录、队伍账号或其他环境。红蓝共享 Assignment 时对双方同时生效。所有操作要求管理员浏览器会话、CSRF、操作原因、幂等键和确认时的 generation/control_version。响应 202 只表示持久受理。

暂停设置持久管理员锁、撤销该环境接入与已签发 API 凭据，并通过既有 suspend journal 回收运行资源；选手切题、重新登录和直接调用激活接口都不能解除此锁。暂停不是内存快照，不保证容器临时文件保留。suspend_pending=false 后才显示暂停完成。

恢复仅允许比赛进行中、暂停清理及 peer 注销确认完成时执行；按原 generation 重新准备环境，不停掉其他环境来腾席位。席位已满返回 409。原本 failed 的环境保留失败结果，解除管理员锁后仍需显式重置。恢复不会恢复旧凭据。

单环境归档永久退休该 Assignment，撤销接入，并清理所有 generation 的受管资源；只有 assignment_cleanup=complete 才能显示已回收。保留成绩、事件、重置历史、规范观测、压缩副本和 Loki 日志，不删除共享镜像，不自动创建容器快照或取证 ZIP。归档后选手观测权限遵循现有退休规则，管理员保留诊断与取证访问。

执行中的重置与控制请求冲突；待审批重置会被拒绝并记录原因。回收中控制器重启后继续持久工作，不手工删除 journal、重置消费游标或用 Sysbox 404 充当资源释放证明。列表保留单环境归档行，暂停和归档环境从准备统计中排除。

验证：`(cd services/match && go test ./... -count=1)`、真实临时 PostgreSQL 集成与 race 测试、Python 单元测试、`pnpm --filter @sysfield/match test:browser`。真实生命周期验收：在独立空闲 Docker/WireGuard 实例设置显式 `SYSBOX_IMAGE` 和 `E2E_RECONCILE_WORKERS=2`，运行 `python3 -m pytest tests/e2e/test_admin_environment_control.py -v`。禁止对生产 cfwg0 执行该隔离测试；可使用独立 VM 或独立 Docker-in-Docker 网络命名空间。

### Compose 服务职责名

比赛实例使用 `api`（控制面）、`gateway`（认证网关）、`access`（WireGuard）、`observation-consumer`（观测消费）、`archive-worker`（归档压缩）、`process-exporter`（进程指标）。例如 `make logs SERVICE=api`、`make restart SERVICE=gateway`。`access` 同时是可选 profile 和服务名称：profile 控制接入层整体，SERVICE 只选择一个容器服务。

此次只调整 Compose 服务键和内部 DNS，镜像中的历史二进制名、环境变量、数据库、数据卷及持久身份保持不变。升级旧服务名时先停止旧控制器/网关/数据面，再创建新服务，禁止同时运行两套控制器或 WireGuard；不要使用 `down --volumes`。现有实例应显式使用自己的 project 与数据目录。
