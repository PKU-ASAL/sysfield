---
title: 职责边界
description: sysfield 与 Sysbox 的职责划分、跨边界动词与释放证据。
---

# Sysbox 与 sysfield 的能力边界

本文是比赛控制面（sysfield-match）与宿主运行时（Sysbox）之间**唯一的边界定义**：谁对什么负责、什么可以跨过这条线、用什么词。字段与协议以[API 契约](../../services/match/api/sysbox.v1.yaml)为准；本文与契约冲突时先改本文，再同步契约与测试。

## 1. 两个权威

一个比赛环境由三样东西组成：**必须存在的宿主资源**、**谁能访问它**、**它发生过的证据**。资源只存在于某台宿主上，只有宿主自己回答得了“现在到底有什么”；比赛规则只存在于控制面。因此只有两个权威：

| 权威 | 系统 | 独占回答 | 明确不做 |
| --- | --- | --- | --- |
| **效果真相** | Sysbox（每台宿主一套） | 这台机器上现在有什么、正在发生什么、能不能安全地动它、动了能不能证明 | 比赛轮次、审批、计分、账号、环境放置 |
| **意图与资格** | sysfield（一个控制面） | 这个比赛应该有什么、属于谁、何时可访问、成绩与证据归谁、环境放在哪台宿主 | 直接操作宿主资源、判断宿主上有什么 |

三条不变量：

1. **意图不进 Sysbox**：flag、队伍、席位、计分、审批不进入 Sysbox 的 API、状态或日志。
2. **效果真相不进入 sysfield 的裁决**：释放只认宿主回执；缓存、推测、单次 404 都不证明“宿主上没有东西”。
3. **未知保持未知**：跨边界时不允许把“结局未知”翻译成成功或失败。

## 2. 跨边界动词

只允许四个动词。幂等键与拓扑身份（topology UID + generation）随动词一起过界。

| 动词 | 方向 | 输入（必须） | 输出 / 证明 |
| --- | --- | --- | --- |
| **converge**（apply / reset / repair） | sysfield → Sysbox | 不可变 revision、拓扑、目标、幂等键、截止时间、输入摘要 | Run 终态、错误类别、断言结果；apply 成功不等于环境 ready |
| **observe** | Sysbox → sysfield | 拓扑；可选 Run / 清点范围 | 阶段与条件、在途 Run、清点结果、health |
| **dispose**（destroy / GC） | sysfield → Sysbox | 拓扑、幂等键、要释放的身份 | destroy Run、**空清理回执**；只有回执证明释放 |
| **export** | sysfield → Sysbox 读取端 | 快照、segment 与字节偏移 | 已提交前缀内的记录流；chunk 完成才推进 checkpoint |

补充规则：

- **幂等键跨边界传递**：sysfield 重试沿用同一个 key；Sysbox 对同一个 key 返回原 Run。
- **截止时间由消费者选择、由运行时执行**：sysfield 把 `deadline_at` 放进请求，Sysbox 在执行时强制；不存在两套互相竞争的收敛截止。
- **未知不重放**：结局未知时只允许 observe / recover / 同 key 重试，不允许新 key 或 force。
- **管理员确认残留不是证明**：worker 不可达时，管理员可以让重置越过“等不到释放证明”继续（见[比赛模型](competition-model.md)中的“确认残留”），但这只是 sysfield 一侧的决定：旧代仍记为未释放，操作继续重试，peer 地址与子网仍被占用，只有 worker 自己的释放证据才能解决它。

### 释放证据

`dispose` 的完成条件只有一个：**宿主能出具与本次释放身份匹配的清理回执，且权威清点为空。**

- 回执必须匹配 Run 身份、排队时间、revision 和租约；后续检查还要求 `unfinished_actions` 为空，以及 `current_recorded` 的 topology UID/state serial 与当前记录一致。
- 缺失状态、未知回执、活动操作或未结动作都阻止元数据删除。消费端不请求 force，空资源列表本身不证明外部资源不存在。
- 两类证据不可混用：仍存在的拓扑必须由已确认的 destroy Run、cleanup 回执和空库存证明；目录缺失必须来自受信任 Sysbox 的成功响应，明确报告 `gone`、无 workspace/state、无在途 Run 和 placement。普通查询的 nil、单独的 HTTP 404、字段缺失或身份矛盾都不授权释放；终态提交遇到相反证据必须阻断。
- 释放意图先写入持久 journal，再观察或调用 provider。空 `external_ref` 只表示本地未记录回执，不证明 provider 从未受理。
- 释放在 worker 上失败时，该行保留 Run 引用并继续持有拓扑。控制器每轮先向 worker 查询：已释放则进入元数据删除；否则按退避把同一意图交给下一次尝试，新尝试使用新 key，旧行留作历史。重试不设上限，失败 5 次后升级为需要人工排查。
- 失败的 apply 从不原地重试；被 worker 以内容冲突拒绝的 apply 与失败 apply 同样交给重建、暂停或归档清理。

`archive_cleanup_absent` 表示本次结清依赖目录缺失，`archive_cleanup` 表示使用 provider 确认的释放；两者都不推断环境是否从未创建。

## 3. 能力清单

**Sysbox 有**：拓扑与不可变 revision、graph/plan、Run 与 action journal、CAS 与租约、执行授权与宿主监督、Provider SPI（Docker/libvirt/Firecracker/network）、资源 UID/generation 与身份 codec、`OwnedInventory`、Destroy 收尾与 GC、fenced GC、拓扑查询。

**Sysbox 没有**：比赛与队伍模型、flag/计分、账号与审批、环境放置、跨宿主编排、通用 workflow、第二个产品的安装布局与观测语义。

**sysfield 有**：Campaign/Match/Assignment/席位/generation、flag 与 awards、身份与资格（账号、team token、OIDC、观测租户）、worker 放置与容量、赛题分发、Run 编排/重试/诊断、清理证据链、观测授权与导出、归档。

**sysfield 没有**：直接执行宿主命令、自己判断宿主上有什么、自己证明资源消失。

## 4. 概念对照

| 概念 | sysfield | Sysbox | 唯一说法 |
| --- | --- | --- | --- |
| 执行宿主 | worker | host（API + agent + host-supervisor） | 一台带完整 Sysbox 的机器；worker 名即该宿主注册的 agent 身份 |
| 环境 | Assignment + generation | topology + generation | 一个拓扑 = 一个环境；generation 是一次运行代，由 sysfield 决定、Sysbox 执行并记录 |
| 赛题版本 | scenario revision / `RuntimeRevision` | revision（不可变 workspace） | 同一份不可变内容；sysfield 发布到每个 worker |
| 操作 | runtime operation | Run / action | 一次带幂等键的意图执行 |
| 放置 | `runtime_placements`：环境 → worker | topology → 本机 agent 的绑定 | **两层不同概念，不得混用**；sysfield 不消费 Sysbox 的 agent 选择 |
| 清理 | `assignment_cleanup=complete` + 回执 | destroy Run + empty cleanup receipt | 只有宿主回执能证明释放 |
| 未知 | unknown 诊断 | error category / unknown effect | 三值之一，不翻译 |
| 观测 | 授权、查询、导出、归档 | 不持有观测归档；Tetragon 由 worker 栈部署 | 归档是独立权威，Sysbox 只提供宿主原语 |

## 5. 单宿主部署与规模化

**一个 Sysbox 实例 = 一台宿主**：同一台机器上的 API、agent、host-supervisor 和状态库构成一个实例，不与别的宿主共享数据库、签名密钥或 agent 注册。一个实例只服务一个 agent；不支持一个 API 管多台宿主。

**扩展靠 sysfield 接入更多实例**：

- 控制面登记 N 个 worker；登记保存在数据库 `workers` 表（迁移 042，`SYSFIELD_WORKER_REGISTRY=database`），旧实例仍可用 `SYSFIELD_SYSBOX_WORKERS_JSON` 等四个环境变量并用 `worker import` 迁移。每个 worker 是一套完整、独立的 Sysbox。
- 环境只落在一个 worker 上：第一次 apply 前由 sysfield 选定并写入 `runtime_placements`，之后该拓扑的全部调用只发往这台；**不迁移、不拆分**。
- 同一 Match 的不同 Assignment 可以落在不同 worker 上；重置后新一代优先留在原 worker。
- 容量按 worker 计算（`capacity` 或 Sysbox 自身准入；放置前先做只读 admission-check，见[worker 与环境放置](workers-and-placement.md)）；清理未完成的环境仍占名额；无可用 worker 时不发请求并重试。
- 增减 worker 用 `./sysfield worker add / cordon / capacity / retire`：add 依次探测、登记为 `pending`、回填赛题并核对摘要、再激活，无需重启服务；下线先 `cordoned` 排空，再 `retire`（终态，不删除）。步骤见[管理 worker](../guides/workers.md)。

**明确不支持**：一个 Sysbox 跨多台宿主、环境跨 worker 拆分或迁移、一个 API 多个 agent、控制面多实例 HA（这是控制面自身的课题）。

## 6. 身份与命名

- 跨边界身份只有 `OwnedObject` 的五个字段：`kind`、`external_id`、`owner_uid`、`resource_uid`、`generation`。
- provider 内部派生的身份（Firecracker 运行目录路径哈希、libvirt 目录名哈希）只在 provider 内部使用，**不得跨层比较或泄露**。
- 允许出现的“格式边界”标识符固定为：赛题包里的 `sysbox/` 目录前缀、持久列名 `sysbox_revision` / `agent_id`、放置协议串 `agent.v1`、以及 sysfield 自己的归档目录 `campaigns/observations`。新增任何此类标识符必须同时更新本文与架构测试。

## 7. 错误、重试与未知

三层各自重试、权威不同：

| 层 | 谁重试 | 重试对象 | 未知的含义 |
| --- | --- | --- | --- |
| 意图层 | sysfield | 提交同一个幂等键 | 尚未确认受理，重试原请求 |
| 效果层 | Sysbox | 在租约内完成或收敛 | 结局未知，保留证据，等待 observe/recover |
| 观测层 | 消费者 | 从已提交前缀重读 | 缺失或截断是错误，不是空结果 |

错误码的处理方式是**两个字段**：

- `error_class`：契约枚举的语义类别（`retryable` / `terminal` / `unknown` / `needs_operator`），消费端只按它决定动作；
- `error_code`：有长度/字符集限制的**不透明诊断值**，原样持久化与展示，不驱动行为。

**Run 创建前的准入拒绝不是 Run 失败。** worker 可以因为容量、心跳、调度状态拒绝提交；此时没有 Run、没有效果、也没有 payload 冲突。消费端保持同一个不可变请求并重试，不进入重建或人工处置。只有同一幂等 key 绑定了不同请求，才是 payload 冲突。

时间预算、诊断值与人工动作的完整表格见[卡住处置合同](../runbooks/stuck-environments.md#卡住处置合同)；本文只规定归属：执行授权的租约由 Sysbox 承担，apply 截止由 sysfield 选择、Sysbox 执行，清理退避属于 sysfield 的意图层。

## 8. 变更流程

任何跨边界字段、词汇或语义的变更，必须同时更新：本文、`sysbox.v1.yaml` / `sysfield.v1.yaml`、兼容清单 `sysbox-runtime-compat.v1.json`，以及 `services/match/tests/architecture/vocabulary_test.go` 与 Sysbox 侧的架构测试。只改一边的 PR 不完整。

## 9. 边界之外

本文只定义跨边界的当前契约，不记录路线图。控制面多实例 HA、物理机 worker provider、跨 worker 的统一观测查询、错误码之外的新协议，都属于各自指南或 [ROADMAP](../project/roadmap.md)；未列入第 2 节动词的行为不能从现有能力推导。
