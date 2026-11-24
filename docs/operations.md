# 日常运维

本文只讲**运行中的实例怎么使用、怎么恢复**。首次安装、配置、升级与迁移见[部署与配置](deployment.md)；比赛生命周期见[比赛运行](competition.md)；资源卡住时的判定规则见本文的[卡住处置合同](#卡住处置合同)。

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

## 体检：`./sysfield doctor`

一条只读命令，一次报完整个实例的问题；不改任何东西，也不打印任何秘密（只说哪个变量有问题）。输出每项是 `ok`、`warn` 或 `FAIL`，有失败时退出码为 2。

| 检查 | 内容 |
| --- | --- |
| 环境文件 | 权限是否过宽（应为 0600）；compose 要求的变量是否都已设置（从 `deploy/compose.yaml` 读取，不另维护清单）；主密钥、WireGuard 私钥、控制令牌的长度和格式；数据库、Grafana 密码是否还是缺省或过于简单的值 |
| 磁盘 | 数据根目录和 Docker 存储（`docker info` 的 `DockerRootDir`）剩余空间，低于 20 GiB 或 10% 告警 |
| worker | 已登记的每台 worker 是否以自己的名字应答 Sysbox、接入网关与观测读端是否可达、子网库存是否应答；未设置 `capacity` 或已 `cordoned` 会提示；手写变量与 `workers.json` 同时存在会报失败 |
| API | `/health`、`/ready` |
| 检测与评分 | 每个 `<数据根>/detector/<比赛>/`：四个密钥文件是否齐全且不可被所有人读取、发布模式、检测服务 `/healthz`、评分报告是否新鲜且无错误 |
| 容器 | 本实例的容器是否都在运行、有无 `unhealthy` |

**服务凭据到期以平台为准。** `doctor` 用一次性容器运行只读命令 `service-credential-status`，读取平台自己的列表（状态 `active`/`expired`/`revoked`/`issuer_disabled` 和到期时间；不含令牌），所以管理页里的撤销、重签、签发者被停用都能被看到：没有可用凭据报失败，剩 7 天内告警。`detector up` 在 `detector.env` 里记下签发时使用的管理员（`CREDENTIAL_ADMIN`）供它查询；查询不到（没有记录、平台不可达、`--no-containers`）时退回到签发时记下的推算值并标明 `recorded estimate`。轮换时先签发新的、再撤销旧的：同一身份有多张时 `doctor` 取最晚到期的有效那张。

## 比赛日常操作

账号审批、报名、配对、赛题增删、开场、重置与结束操作见[比赛运行](competition.md)。归档保留历史；只有 `assignment_cleanup=complete` 表示对应环境、接入和拓扑已释放，HTTP 202 只代表持久受理。

### 管理员单环境暂停、恢复与归档

操作目标是单个 Assignment，不改变全场赛题目录或其他环境；红蓝共享环境会同时受影响。操作要求管理员会话、CSRF、原因、幂等键及确认时的 generation/control_version。

- **暂停**：设置管理员锁、撤销接入与凭据，经 journal 停止资源；不是内存快照。
- **恢复**：比赛仍在进行、暂停和 peer 注销完成后，按原 generation 准备环境；不恢复旧凭据，不停掉别的环境腾位。失败环境仍需显式重置。
- **归档**：永久退休该 Assignment，清理各 generation 的运行资源，保留成绩与证据；不自动生成取证 ZIP。

执行中的 reset 与控制操作互斥。控制器重启后从持久工作继续；不要手工删除任务来解除状态。

## 资源执行与诊断

资源意图以数据库 journal 为准。未知受理不能换 key 重试；资源释放必须同时有运行完成与权威库存为空的证据。

管理端环境详情页的“运行位置”，或 `GET /v1/assignments/{assignment_id}/runtime`，给出一个环境在运行层的位置：每一代的拓扑名、所在 worker、最新一条运行日志（意图、状态、Run ID、错误码、尝试次数、已失败的重试次数）和诊断，以及最近一次 reset 请求的状态、旧/新 generation 与失败原因。它只读控制面自己的记录，不访问 worker。重置或清理迟迟不推进时，看最旧的一个诊断不是 `settled` 的代。

每个诊断值的含义、自动动作、人工动作和证据要求见下文的[卡住处置合同](#卡住处置合同)。需要判断“该等、该查还是该在 worker 上收尾”时，以该合同为准。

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

### 环境因资源不足迟迟起不来

症状：环境一直创建中；`GET /v1/assignments/{id}/runtime` 诊断为 `waiting_for_worker`，错误码 `worker_admission_refused`
（所在 worker 拒绝，日志里是 `capacity admission rejected: <worker>:capacity_cpu_insufficient`，后缀也可能是内存或磁盘）或
`placement_unavailable`（没有可选 worker）。放置只写一次、不会换 worker，所以这个请求会按同一幂等键一直重试，直到所在 worker 有空位。
原因、证据和预防见本节末尾的[为什么会堵，以及预防](#为什么会堵以及预防)。

先判断是真的满了，还是名额被泄露占着（只读）：

1. 列出该 worker 上的活跃环境（口径同控制面 `liveLoad`：已放置且最新运行操作不是已成功的释放），连同队伍和是否 `active`。
   诊断为 `awaiting_cleanup`、`retrying_cleanup`、`needs_recovery` 的环境没有被证明释放，仍占着名额：先按下面的[卡住处置合同](#卡住处置合同)
   让清理完成，不要换节点。
2. 对被拒绝的 Assignment 看 `runtime`，确认错误码是准入拒绝，而不是别的失败。

处置按影响从小到大：

| 办法 | 做什么 | 说明 |
| --- | --- | --- |
| 等它自己腾位 | 什么也不做 | 队伍切换赛题时，旧环境进入 `suspend`，释放被证明后名额才还给 worker，被拒绝的请求随后自动被接纳。**每队同一时刻只有一个活跃环境** |
| 腾位 | 暂停或归档该 worker 上空闲的环境（测试队、已放弃的环境） | 管理员单环境暂停可逆；释放被证明后，被拒绝的请求用同一个幂等键自动重试。不改配置，不重启 |
| 指定 worker 重置 | 管理员对被堵住的 Assignment 发起重置，并在请求里带 `placement` | 见下 |

**指定 worker 重置**（管理员）：`POST /v1/assignments/{id}/reset` 的请求体增加 `"placement": {"mode": "require" | "avoid", "worker": "<worker 名>"}`。放置只写一次、不能改，所以这是产生新一代、让新一代按要求放置；旧一代照常清理，释放被证明后才复用其网段和地址。

- `avoid`：新一代不放到该 worker；其他规则不变（上一代若在另一台且能接纳，仍优先留在那里）。
- `require`：新一代只能放到该 worker；它不可用、已 `cordoned` 或已达 `capacity` 时**不会改放别处**，环境以 `placement_unavailable` 等待，直到它能接纳。
- 只有管理员可以带 `placement`（选手带了返回 403）；worker 名必须是已登记的，模式必须是这两个之一（否则 400）。同一个幂等键换了 `placement` 视为不同请求。
- 提示只对这一代有效，随新一代在同一个事务里写入；下一次重置不继承。放置记录写入后以放置记录为准。
- 带 `placement` 的重置是管理员在搬环境，**不计入该队的自助重置次数和冷却**。不带 `placement` 的管理员重置沿用原来的行为：不检查配额，但开始后会计入该队已用次数。
- 状态会丢，和任何重置一样；旧环境所在 worker 不可达时清理证明凭不到，重置会停在清理阶段，见[卡住处置合同](#卡住处置合同)（放弃不可达 worker 上残留的操作在[设计](ongoing/reset-to-worker.md)中，尚未实现）。

旧办法（不推荐，影响全局）：给满载 worker 设 `cordoned` 或压低 `capacity` 并重启 `api` 后再重置。

不要做：换新的幂等键重试；手工删除任务；直接改 `runtime_placements`；在 worker 上手动杀容器（释放必须有运行完成加权威库存为空
的证据）；把 worker 从清单里删掉（它上面的拓扑会报错，下线要先 `cordoned`）。

#### SLA 探测与它的告警

多机下每台 worker 用自己的 Blackbox 探测本机环境（见[多宿主运行](distributed-runtime.md)）。三条告警：

| 告警 | 含义 | 处置 |
| --- | --- | --- |
| `sysfieldSLAProbeHostUnreachable` | Prometheus 抓不到某台 worker 的 Blackbox（`up==0`，持续 3 分钟）。它名下环境的序列是**缺数据**，不是服务宕机（宕机是 `probe_success==0`） | 看那台 worker 的 `blackbox` 容器和管理地址 |
| `sysfieldSLAWorkerUnprobed` | worker 已登记但没有自己的探测，它的环境完全没有被探测 | 在 worker 上启用 `observe`，或升级后重新 `worker init` 与 `worker add` |
| `sysfieldSLAWorkerUnreadable` | 收集器列不出某台 worker 的环境（它的 Sysbox 不答），目标暂时缺失 | 按[卡住处置合同](#卡住处置合同)看这台 worker |

### 为什么会堵，以及预防

**原因。** 早期控制面按“活跃环境个数最少”选 worker，现在放置前直接问各 worker 的 Sysbox“这个环境你现在准入吗”，放不下的不选（见[多宿主运行](distributed-runtime.md)），一个拓扑放置后永不更换；worker 的 Sysbox 按自己的 CPU 和内存准入。
回答是一次读数而不是预留：旧版 Sysbox 没有这个接口、没有新鲜清点或读取失败时按“未知”处理（退回按剩余容量或个数），较重的赛题仍可能被放到一台已经放不下的 worker 上；那台 worker 拒绝最后一个环境后，控制面按设计不换 worker，只对同一请求
退避重试，直到它释放 CPU。表现是该队环境一直 `creating`，另一台 worker 却可能是空的。放置规则见[多 worker 运行](distributed-runtime.md#环境如何分配到-worker)。

**证据。** 2026-11-22 真实栈 `e2e-multihost-detection`（两台 6 vCPU/6 GiB 的 worker，三队并发）失败：三个队的第三道题 `L2-legacy-portal` 都被放到
`worker-a`，第三个环境被拒绝 35 次（每分钟一次，同一幂等键），约 30 分钟后超时，`worker-b` 上只有较轻的前两道题。当时 harness 登记 worker 没有设置
`capacity`，所以“按个数限流”这一层没有起作用。E2E 因此加了 `worker_capacity` 参数（默认 0，保持“只由 worker 自己准入”，`e2e-worker-admission` 依赖
这一点）；部署和检测套件的共享 fixture 默认每台 2 个，可用 `E2E_WORKER_CAPACITY` 覆盖。

**生产现状（2026-11-22 只读核对，1120 联测）。** `worker-01`、`worker-02` 在 `SYSFIELD_SYSBOX_WORKERS_JSON` 里都只有 `token`，没有 `capacity`，
也没有 `cordoned`；活跃环境个数 5 和 4，分布均衡，没有 `worker_admission_refused` 记录。风险没有发生，但结构上与 E2E 失败时相同。
**2026-11-23 维护者决定接受现状**，暂不配置 `capacity`，也不加阻塞告警。

**如果要预防，做这三件事（当前未采用）：**

1. 给每台 worker 设置 `capacity`：取这台 worker 在最重赛题组合下能同时准入的环境数（worker 的 vCPU、内存除以最重赛题的占用，Sysbox 拒绝日志里有数字，再留余量），
   保守起步。超过上限时控制面不选这台、也不记录放置，环境以 `placement_unavailable` 等待，空位出现后放到另一台。已有放置不变。改配置需要重启 `api`，流程同上。
2. 加告警：apply 处于 `worker_admission_refused` 超过 5 分钟。只读查询：
   ```sql
   SELECT o.topology, o.status, o.error_class, o.attempts, now() - o.updated_at AS since_update
   FROM assignment_runtime_operations o
   WHERE o.intent = 'apply' AND o.error_class = 'worker_admission_refused'
     AND o.status NOT IN ('succeeded', 'handed_off');
   ```
3. 容量规划：新增赛题要在每台 worker 上各实测一个环境的 CPU/内存，再回写 `capacity`；赛题变重时重新核对。

放置与准入度量不一致的根本方向（按赛题占用加权放置，或在 Sysbox 尚未接受任何 Run 之前有限次重选 worker）尚未决定，见 [ROADMAP](ROADMAP.md#worker-放置与准入的度量不一致)。

## 卡住处置合同

本节回答三个问题：**一次操作最多等多久、超时后归入哪个状态、到那个状态时谁做什么。** 它把散落在控制面、Sysbox 与适配层的预算收在一处；字段与诊断值以[API 契约](../services/match/api/sysfield.v1.yaml)与[边界文档](boundaries.md)为准。如何读取运行视图与只读诊断工具见[资源执行与诊断](#资源执行与诊断)；真实事故的根因与回归见[事故记录](incidents/README.md)。

### 时间预算与超时归宿

部署默认值以 [`.env.example`](../.env.example) 与 [Compose](../deploy/compose.yaml) 为准；括号内是程序在未配置时的回退值。

| 预算 | 部署默认 | 谁设置 / 谁执行 | 超时后的归宿 |
| --- | --- | --- | --- |
| 控制面轮次间隔 | 5 秒（`SYSFIELD_RECONCILE_INTERVAL`） | sysfield | 本轮未完成的操作留到下一轮，不改变状态 |
| 单次适配层请求 | 5 秒 | sysfield 适配层 | 请求失败按可重试处理；不据此推断宿主状态 |
| 单步操作预算 | 10 秒 | sysfield 循环 | 该步骤本轮未推进，下一轮重试 |
| Apply 截止 | `min(ready_deadline, now + SYSFIELD_APPLY_TTL)`，部署 25 分钟（`deploy/compose.yaml` 缺省 `25m`；程序回退 12 秒） | sysfield 选择、Sysbox 执行 | Sysbox 以 `convergence_deadline_exceeded` 结束 Run（类别 `unknown`）；控制面判为 `apply_failed`，环境进入等待清理 |
| 环境就绪期限 | 30 分钟（`SYSFIELD_READY_TTL`） | sysfield | 未按期就绪由比赛决策处理；不自动删除资源 |
| 执行命令租约 | 30 秒（`agent.lease.command_ttl`） | Sysbox | 未续期的命令回到可投递；结局未知时保留证据，不重放新 key |
| 命令续期间隔 | 30 秒（`agent.lease.renew_interval`） | Sysbox Agent | 同上 |
| 执行授权上限 | 5 分钟 | Sysbox | 到期即失效；被中断的 Run 失败且不记断言 |
| 无显式截止时的收敛期限 | 15 分钟（`supervisor.converge_timeout`） | Sysbox | `convergence_deadline_exceeded`，类别 `unknown` |
| 宿主巡检间隔 | 30 秒（`supervisor.interval`） | Sysbox | 只更新观测；不推进操作 |
| 清理失败退避 | 30 秒起、加倍、最长 10 分钟；5 次后诊断升级 | sysfield | 不设重试上限；从“重试中”升级为“需要人工”，见下表 |
| `gc` 预览扫描 | 30 秒 | Sysbox 命令 | 扫描失败拒绝输出候选，不返回部分结果 |

**截止时间只有一个。** 控制面把 `deadline_at` 放进 Apply 请求，Sysbox 在执行时强制它；不存在第二套互相竞争的收敛截止。没有显式截止时才使用 `converge_timeout`。

### 诊断 → 自动动作 / 人工动作 / 证据

诊断值由 `GET /v1/assignments/{id}/runtime` 与运行视图给出；它只读，不改变控制器的下一步。

| 诊断 | 自动动作 | 人工动作 | 证据 |
| --- | --- | --- | --- |
| `settled` | 无 | 无 | 终态 Run 或已被新意图接管 |
| `in_progress` | 下一轮继续观察 | 无 | 最近一次运行观察 |
| `waiting_for_worker` | 每轮重试放置或接纳，尚未创建 Run | 检查 worker 清单、`capacity`、`cordoned`、可达性，以及 worker 的 CPU/内存是否已满 | 错误码 `placement_unavailable` 或 `worker_admission_refused` |
| `awaiting_cleanup` | 不再原地重试 Apply；等待重建、重置或归档接手清理 | 决定重建 / 重置 / 归档；必要时在所属 worker 上排查 | 失败 Run 的 `error_class` 与 `error_code`；宿主 `sysbox status <topology>` |
| `retrying_cleanup` | 按退避重新提交释放；每轮先问 worker 是否已释放 | 观察；连续失败时准备介入 | `retries`、最近一次错误、清理回执 |
| `needs_recovery` | 继续重试（不设上限） | 在所属 worker 上检查拓扑；`needs_operator` 类别先解决身份/状态冲突再重试 | `retries ≥ 5` 或 `error_class=needs_operator`；`sysbox status` 的未结动作与最近清理回执 |

正在清理旧代的 reset 可以在管理员确认无法继续等待时放弃：请求变为 `abandoned`，旧 generation 进入隔离，不标记 released，也不阻塞同队其他 Assignment；释放 intent 和后台重试继续。运行视图的 `reset` 字段显示该状态和放弃原因。

`error_class` 是唯一的行为依据：`retryable` 可同身份重试、`terminal` 本次结束、`unknown` 只能观察/恢复、`needs_operator` 自动重放会猜测状态。`error_code` 只用于诊断展示。

### worker 不可达时的重置

症状：环境重置停在 `running`，运行视图里旧一代的诊断是 `awaiting_cleanup` 或 `retrying_cleanup`，所在 worker 已经宕机、断网或被撤走；旧代的暂停永远得不到证明，接入 peer 无法在它的网关上注销，重置提交新一代需要的三项条件永远凑不齐。

处置：

1. 先确认 worker 真的不可达（`./sysfield doctor`、`./sysfield worker list`、直接探测它的 Sysbox）。能恢复就先恢复，旧代会自己被清理。
2. 不能恢复时，管理员对每个受影响的 Assignment 确认残留，带上原因：`POST /v1/assignments/{assignment_id}/generations/{generation}/residue`，请求体 `{"reason": "worker-02 机房断电，预计三天后恢复"}`。接口会先探测该 worker：它仍在应答就拒绝（409 `residue_worker_answering`）；没有正在等待该代的重置、该代已被证明释放、worker 对不上，也都拒绝并给出各自的 code。
3. 确认之后重置继续：新一代放到别的 worker（回避出事的那台，或用[指定 worker 重置](#环境因资源不足迟迟起不来)里的 `placement` 指定），旧代照常保留。

**要知道的：**

- **这不是释放。** 旧环境可能仍在那台 worker 上运行：它的操作仍未完成并继续重试，接入 peer 仍登记、地址仍被占用，子网和隔离仍被持有。运行视图的 `residue` 字段记录谁、何时、为什么、当时看到了什么；`resolved_at` 只在 worker 自己给出释放证据后出现，不会因为时间过去而出现。
- 旧代的 flag 对新一代无效，旧环境里拿到的 flag 提交会被判错误。
- 选手在旧环境里的状态不会带到新环境（和任何重置一样）。
- 残留会长期占用子网下标；worker 被永久撤走时要在退役时逐条交代：先 `worker cordon`，再 `worker retire NAME --admin … --reason … --carry-residue`（见[分布式运行时](distributed-runtime.md)）。
- 只能对不应答、已停用或不在登记里的 worker 确认；这是有意的，防止把它当作绕过正常清理的通用办法。

### 人工收尾步骤

#### 隔离网络：净空间已建、身份未写回

现象：删除返回“ownership record has no recorded incarnation”；`sysbox status` 显示未结动作，Destroy 反复失败。

1. 在所属 worker 上确认所有权记录与命名空间名（记录路径由网络名派生，`/var/lib/sysbox/networks/` 下）。
2. `ip netns list` 确认该命名空间仍存在，且不属于其他拓扑。
3. 只在该记录确实属于本拓扑、且没有其他方式证明它被替换时，手工 `ip netns delete <name>`。
4. 重新提交 Destroy；成功条件仍是空清理回执。

不要为了让 Destroy 通过而删除所有权记录或放宽坐标校验。

#### libvirt：目录存在但没有托管记录

现象：`sysbox-lv-*` 目录存在，但没有 `.sysbox-managed.json`（崩溃早于第一次记录写入），无法归属到 owner。

1. `virsh list --all` 确认没有对应域；检查目录里的 `.sysbox-owner.json`（域名与 UUID）。
2. 不能证明归属时不要删除；把它作为未归属残留登记，按主机巡检处理。
3. 有托管记录且 `ready=false`、同 UUID 的域不存在时，正常 Destroy 会清理该目录；`ready=true` 的目录是删域后按策略保留的存储，不属于残留。

#### 提交期授权核对失败

现象：Apply 已经执行成功，但提交时的授权核对失败，控制面看到失败。

按代码路径不会卡住：Run 以失败结束，环境进入 `awaiting_cleanup`，由重建/重置/归档接手。该路径的真实链路覆盖情况见[运行架构收尾](ongoing/README.md#运行架构收尾)。

## 观测查询与导出

Grafana 仅对管理员开放；蓝队使用按 Assignment 授权的观测工作区。在线 stream 查询使用时间范围和不透明游标，每段最长 24 小时。查询结束不证明规范归档无丢失；授权与完整性规则见[观测与证据](observation.md)。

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

### 游标跨重启有效，主密钥轮换会使其失效

gateway 重启不会让观测导出游标作废：签名密钥由 `SYSFIELD_MASTER_KEY` 派生，重启前后相同。会使在途游标失效的只有轮换主密钥。
轮换后，检测服务这类保存了 `resume_cursor` 的消费者会收到 `410 {"error":"cursor_expired"}`，应丢弃断点并从头重读；
`GET /v1/sources` 在它们重读完成前会显示 `catching_up`。不要把 400 当作过期处理：游标属于别的环境是调用方的错误。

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

### 用命令行签发检测与评分凭据

检测服务（`detector`）和评分服务（`scorer`）的凭据可以不经过管理页，由控制节点上的一次性容器签发，令牌只写进文件，不打印、不经过命令行参数。身份和权限由 profile 固定，不能自己填：

| profile | 服务身份 | 权限 |
| --- | --- | --- |
| `detector` | `detector` | `analysis:observations:read` |
| `scorer` | `scorer` | `scoring:read`、`scoring:adjustment:write` |

```sh
docker compose --project-name <project> --env-file <env 文件> -f deploy/compose.yaml \
  run --rm --no-deps -v /etc/sysfield/detector:/out api \
  issue-service-credential --campaign <比赛 ID> --profile scorer \
  --admin <管理员邮箱或用户 ID> --out /out/scorer-platform-token
```

- 容器内用户是 `app`（UID/GID 10001），写出的文件为 0640，属主 10001:10001，与检测服务容器的缺省用户一致，目录需要允许该用户写入。
- `--admin` 必须是一位**已批准的管理员**：凭据按这位管理员的名义签发，规则与管理页相同，管理员被停用或撤权，凭据随之失效。命令不会创造新的签发者。
- 有效期 `--days` 1 到 30，缺省 30；凭据只绑定 `--campaign` 这一场。
- 幂等：`--out` 已存在且里面是这场比赛、这个 profile 的有效凭据时什么也不做；里面是别的内容时报错且不覆盖，需要先移走。
- 目的文件在签发前先创建；如果写出失败，刚签发的凭据会被立刻吊销，不会留下无人持有的令牌。
- 其他一次性运维子命令（如 `local-admin-reset`）用同样方式运行：同一个镜像、`run --rm --no-deps api <子命令>`。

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
- 独立观测盘、封存与压缩：见[观测与证据](observation.md)。
- worker、放置、网关与子网库存：见[多宿主运行](distributed-runtime.md)。
- 安装、配置、升级、迁移与私有输入：见[部署与配置](deployment.md)。
