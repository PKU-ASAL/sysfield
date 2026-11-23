# 动态 worker：运行时增删与退役（设计）

状态：设计，待评审，未开工。范围：不重启 `api` 与 `gateway` 就能登记、停用和退役 worker；不改变“放置只写一次、永不更换”。
手动把环境切到另一台 worker、以及 worker 不可达时的残留处置，见[重置时指定目标 worker 与放弃残留](reset-to-worker.md)。

## 1. 现状（已核对代码）

| 事实 | 位置 |
| --- | --- |
| worker 清单是四个按名字索引的环境变量，**进程启动时读取一次** | `cmd/sysfield-match/main.go`、`runtime_workers.go`；`cmd/sysfield-gateway/config.go` |
| `sysfield-match` 读 `SYSFIELD_SYSBOX_WORKERS_JSON`（建 Fleet）、`SYSFIELD_GATEWAYS_JSON`（接入网关注册表）、`SYSFIELD_SUBNET_INVENTORY_URLS`；`sysfield-gateway` 读 `SYSFIELD_OBSERVATION_WORKERS_JSON` | 同上 |
| 启动时逐个核对每台 worker 的运行时能力，任何一台不满足就拒绝启动 | `cmd/sysfield-match/resource_execution.go`、`adapter/sysbox/capabilities.go` |
| 运行中 `Fleet.Workers()` 每 5 秒（探测 TTL）并发探测一次能力，得到 `Available`，与 `Capacity`、`Cordoned` 一起交给放置 | `adapter/sysbox/fleet.go` |
| 放置 `placement.Choose`：不可用、已 cordon、达到 capacity 的 worker 不参与；上一代所在 worker 优先，否则个数最少，同数按名字 | `core/placement/placement.go` |
| 拓扑所在的 worker 不在清单里时，对它的任何操作报 `ErrWorkerNotRegistered`，不会改发别处 | `Fleet.route` |
| 已有的登记手段：`./sysfield worker add/cordon/uncordon/capacity/adopt`（#133）维护 `workers.json` 并渲染四个变量，**不重启服务，生效仍要重建 `api` 与 `gateway`** | `scripts/worker_registry.py` |
| `sysfield-gateway` 已经有数据库连接（`SYSFIELD_DATABASE_URL`） | `cmd/sysfield-gateway/main.go` |

结论：登记信息的**格式和校验已经统一**（#133），缺的是**运行时生效**和**状态与审计的持久记录**。

## 2. 目标与不变量

目标：

1. 增加 worker 不用重启 `api`、`gateway`，也不打断正在进行的环境操作。
2. cordon、uncordon、capacity 改动即时生效，且有谁、何时、为何的记录。
3. 退役一台 worker 有明确的前置条件，不会留下没人认领的资源。

不变量（来自 AGENTS.md，设计不得破坏）：

- 一个拓扑的 worker 记录于第一次 Apply 之前，永不更改；不猜放置。
- “未知”不是“成功”也不是“失败”：不可达的 worker 不等于已退役，更不等于资源已释放。
- 释放只由匹配的 Run 完成加权威的空库存、或权威目录里的缺失来证明。
- 一个控制器，每台 worker 一套完整 Sysbox。
- 令牌不进日志、仓库、赛题包和测试产物。

非目标：把一个环境拆到多台 worker；迁移运行中的环境；worker 令牌轮换（需要 worker 侧重启，另议）；管理页界面（先做一次性命令）。

## 3. 方案

### 3.1 登记放进数据库：`workers` 表

不采用“热加载 `workers.json`”的理由见 §5。表（迁移 041，示意）：

| 列 | 含义 |
| --- | --- |
| `name`（主键） | 必须等于该 worker 的 `SYSBOX_AGENT_ID`，不可改名 |
| `state` | `pending`、`active`、`cordoned`、`retired` |
| `sysbox_url`、`gateway_id`、`gateway_url`、`observation_url`、`inventory_url` | 非秘密的端点 |
| `sysbox_token_enc`、`gateway_token_enc`、`observation_token_enc` | 令牌的密文（见 §3.2） |
| `capacity` | 与现在相同，0 表示只由 worker 自己准入 |
| `state_reason`、`state_changed_by`、`state_changed_at`、`created_by`、`created_at` | 审计 |
| `version` | 乐观并发，每次变更加一 |

状态转换（其余一律拒绝）：

```
            通过探测与赛题回填
 pending ──────────────────────▶ active ◀──── uncordon ──── cordoned
    │                              │ cordon ─────────────────▶ │
    └────── 放弃登记（无放置）──▶ (删除行)                         │
                                   active / cordoned ── retire ──▶ retired（终态，行永远保留）
```

- 只有 `active` 参与放置；`pending`、`cordoned`、`retired` 都不放新环境。`cordoned` 保留已有环境，行为与现在一致。
- `retired` 是终态，行不删除：放置历史、释放证据和审计都指向它。同名不能重新登记。

### 3.2 令牌的存放

数据库此前不存任何可还原的机密（凭据只存哈希）。worker 令牌必须能还原，因为控制面要拿它调用 Sysbox。方案：用 `SYSFIELD_MASTER_KEY` 派生一把专用密钥（与网关游标密钥同样的派生方式，标签是固定的、带版本号的字符串，实现时确定），AES-256-GCM 加密后存库，`name` 作为附加认证数据。

- 数据库备份和只读账号看不到令牌明文。
- **主密钥轮换会使这些密文失效**，而主密钥本来就不允许在比赛期间轮换（它同时派生 flag canary 和网关游标）。要在 `docs/deployment.md` 的主密钥一节补上这一条，轮换流程要包含“重新登记令牌”。
- 日志、错误、探测结果都不得带令牌，沿用 `ParseWorkers` 的写法：错误不引用输入。

### 3.3 运行时生效

- `api` 与 `gateway` 周期读取 `workers` 表（建议 5 秒，与现有探测 TTL 一致；也可以用 `LISTEN/NOTIFY` 提前唤醒），按 `version` 比较，有变化才重建。
- 重建 Fleet 时先对**新增**的 worker 做能力探测，通过才换入；失败保留旧的 Fleet，并把原因记到 `state_reason` 对应的诊断里。**换入是整体替换，在读写锁下完成**；正在进行的操作持有旧客户端直到结束，不会被打断。
- 一台 worker 从表里消失是不可能的（只会 `retired`）。`retired` 的 worker 仍留在 Fleet 的**路由表**里（只读），因为它上面可能还有没有释放证明的拓扑；不再出现在放置候选里。这保持了现在“拓扑所在 worker 不在清单就报错”的保护：我们让它永远在，而不是让它消失。
- 来源仍然有一条回退：表为空且环境变量存在时，用环境变量（现状行为），并在日志里提示运行 `worker adopt`。表非空时忽略环境变量，并告警。

### 3.3.1 各组件如何支持动态加入（已核对代码）

access、Tetragon、观测消费者都是 **worker 自己栈里的容器**，随 worker 的 compose 启动，控制面不为它们做任何事；控制面只需要“认得”这台 worker。因此要刷新的是控制面里**四份**清单，而不是只刷新 Sysbox：

| 控制面里的清单 | 谁持有 | 用途 | 现状 |
| --- | --- | --- | --- |
| Sysbox `Fleet` | `api` | 把拓扑操作路由到放置记录里的 worker | 启动时建一次 |
| 接入网关注册表（`ForWorker(placement.Worker)`） | `api` | 按放置记录选网关发接入包，查不到就拒绝（`ErrPlacementUnavailable`） | 启动时建一次 |
| 子网库存地址 | `api` | 分配子网时排除各 worker 已用下标 | 启动时建一次 |
| 观测 worker 清单 | `gateway` | 读 worker 的归档；**同时用它的令牌识别 worker 的推送**（`observationlink.Identify`） | 启动时读一次 |

要求：同一个表 `version` 要**一次性换入这四份**，`pending → active` 之前确认四份都已就绪。只换了 Fleet 而网关注册表还不认得，会出现“环境能创建、接入包发不出”的半登记状态。

| 组件 | 动态加入时 |
| --- | --- |
| Sysbox、access、子网库存、观测读端 | 随上面四份清单换入 |
| Tetragon、观测消费者（worker 上） | 无需控制面动作。若它们先于登记启动，推送会被 `gateway` 拒绝，但**会重试**：事件推送非 2xx 返回 `checkpoint retained` 并按 1 秒到 30 秒指数退避无限重试，引用登记每 5 秒重试，所以不丢数据；仍建议先登记再启动，避免日志刷错误 |
| detector、scorer（控制节点，每场比赛一套） | **不感知 worker，无需任何改动**：它们只通过平台 API 的 `analysis/environments` 和 gateway 的导出读观测，路由与授权由控制面按放置记录完成，新 worker 上的环境一旦放置并产生观测就会被读到 |

### 3.4 增加 worker：`pending → active`

一次性命令 `sysfield-match worker-add --join <文件>`（与 `issue-service-credential` 同样的一次性容器路径：连数据库，不需要管理员会话，不开新的 HTTP 接口；`./sysfield worker add` 在探测通过后调用它）：

1. 校验 join 记录（沿用 #133 的 `validate_join`），**探测**：Sysbox 以该名字应答、能力满足、接入网关/观测读端/子网库存可达。
2. 写入 `pending`。此时不参与放置。
3. **赛题回填**：把所有处于 `committed`、`open` 的比赛已发布的 revision 发布到这台 worker，并要求返回的内容摘要与其他 worker 相同；这是导入赛题时现有的逻辑，要拆出成可对单台 worker 调用的函数。回填失败则保持 `pending`，不进入放置。
4. 回填完成后切 `active`，记录操作者。

关闭或归档的比赛不回填；若之后需要在新 worker 上复现，用现有的归档与取证路径。

### 3.5 退役：`cordoned → retired`（已实现；实现上不允许从 `active` 直接退役）

前置条件（命令检查，全部满足才执行；同一个事务内检查并写状态）：

- 先 `cordoned`（保证不会有新放置与之竞争）。
- 这台 worker 上**没有任何尚无释放证明的拓扑**，口径与放置的 `liveLoad` 相同（已放置且最新运行操作不是已成功的释放）。
- 没有未注销的接入租约、没有未释放的子网分配指向它。

不满足时命令列出阻塞项，不提供“强制”。**worker 已经不可达、永远无法给出释放证明**这种情况走[放弃残留](reset-to-worker.md#32-放弃不可达-worker-上的残留)：逐个环境确认残留后，这些拓扑从阻塞项里划出，但保持“未证明释放”，退役时在记录里写明“带残留退役”。

### 3.6 命令与兼容

- 沿用 `./sysfield worker add/list/cordon/uncordon/capacity` 的形态，后端从 `workers.json` 换成表；`adopt` 变成“把环境变量或文件导入表”。
- `workers.json` 不再是真相来源。迁移期两者并存时以表为准，`doctor` 报告不一致。
- 只读的 `GET /v1/admin/workers`（不含令牌）给管理页和 `doctor` 用；写入先只走一次性命令。

## 4. 失败与未知

| 情况 | 行为 |
| --- | --- |
| 新增 worker 探测不通 | 不写入；命令报告原因 |
| 回填中途失败 | 保持 `pending`；可重试，幂等（同一 revision 同一摘要） |
| 运行中某台 worker 暂时不可达 | `Available=false`，不放新环境，已有环境按现有规则退避重试；**不改状态**，不等于 cordon |
| `api` 在换入 Fleet 过程中重启 | 重启后从表重建；表是唯一真相 |
| 两个管理员同时改同一台 | `version` 冲突，后者失败重试 |
| 表里的令牌无法解密（主密钥不对） | `api` 拒绝启动并说明是主密钥问题，不降级、不跳过 |

## 5. 考虑过、没有采用的方案

- **热加载 `workers.json`（文件轮询）**：改动最小，令牌留在 0600 文件里，不引入加密。没有采用是因为：退役的前置条件要和放置记录、租约、子网在**同一个事务**里检查，文件做不到；谁、何时、为何没有持久审计；`api` 与 `gateway` 两个进程各自读文件，可能短暂不一致。它适合作为过渡，但会让“登记”再次分成两处。
- **worker 主动向控制面注册**：需要控制面开一个认证入口接受 worker 的令牌，并信任 worker 的自述；与“sysfield 决定什么该存在，Sysbox 报告什么存在”相反。
- **在 Sysbox 里保存清单**：违反“意图与资格归 sysfield”。

## 6. 影响范围

| 区域 | 改动 |
| --- | --- |
| `migrations/` | 041 新增 `workers`（追加，不改历史迁移） |
| `adapter/postgres` | `WorkerStore`：读写、状态转换、令牌加解密 |
| `adapter/sysbox/fleet.go` | Fleet 可原子替换；retired 保留在路由表；新增对单台 worker 的探测与回填入口 |
| `cmd/sysfield-match`、`cmd/sysfield-gateway` | 从表加载并周期刷新；一次性子命令 `worker-add`、`worker-state` |
| 赛题发布 | 把“发布到每台 worker 并比对摘要”拆成可对单台调用 |
| `scripts/worker_cli.py`、`doctor.py` | 后端换成表；`doctor` 检查表与探测 |
| 文档 | `distributed-runtime.md`、`architecture.md`、`boundaries.md`（若涉及“清单”表述）、`operations.md`、`deployment.md`（主密钥）、三机指南 |

## 7. 验证计划

- 单元：状态转换表的每一格（含拒绝）；令牌加解密与错误不泄露；Fleet 原子替换与旧操作不被打断（`go test -race`）；`Choose` 对四种状态的行为。
- PostgreSQL 集成：并发 `add` 与 `retire`；退役前置条件的每一项（有未释放拓扑、有租约、有子网时都拒绝）；`version` 冲突；表为空回退环境变量。
- 变异检查：关掉“退役要先 cordon”、关掉“回填摘要必须一致”，对应用例必须失败。
- 真实栈（多宿主，需要第三台 worker 虚机）：中途增加一台 worker，新环境能放到它上面；回填前它不接收环境；cordon 后不接收；有环境时退役被拒绝。按约定在功能全部完成后统一跑一次。

## 8. 已决定的问题（2026-11-24 评审）

| 问题 | 决定 |
| --- | --- |
| 令牌放哪 | **加密存库**：用 `SYSFIELD_MASTER_KEY` 派生专用密钥，AES-256-GCM，worker 名作为附加认证数据；明文只在内存里，日志与错误不引用。代价（主密钥轮换使密文失效，须含“重新登记令牌”一步；数据库备份与主密钥必须分开保管）写入 `deployment.md` |
| `gateway` 如何得到清单 | 直接读 `workers` 表（它已有数据库连接）；不新增内部接口 |
| 已关闭或归档比赛的 revision 是否回填 | 不回填，它们不会再创建环境 |
| `retired` 后同名重新登记 | 禁止，换新名字，保证审计链不断 |
| E2E | 单元与集成层覆盖状态机、刷新和退役；真实栈只做“多宿主中途加入一台”，沿用现有两台 lab 中后加入的方式，不扩第三台虚机 |

## 9. 实现拆分

1. **表与刷新**【已实现，迁移 042；增加 worker 与退役尚未做】：迁移 `workers`、令牌加解密、`api` 与 `gateway` 从表加载并周期刷新、四份清单同版本换入；`cordon`/`uncordon`/`capacity` 即时生效；环境变量作为回退来源，`worker adopt` 改为导入表。
2. **增加 worker**【已实现】：探测、`pending`、赛题回填、切 `active`。实现时核实的事实：控制面不保存 bundle 文件，Sysbox 也不能回读已发布的 revision，所以回填的来源是运维给出的赛题目录，以“bundle 摘要等于 revision id”和“worker 返回的运行时 revision 等于平台记录的”双重核对，对不上就整批停止、保持 `pending`（设计 §3.4 里“把已发布的 revision 发布到这台 worker”按此落地）。
3. **退役**：前置条件检查与带残留退役（依赖 [重置时指定目标 worker 与放弃残留](reset-to-worker.md) 的残留确认）。
