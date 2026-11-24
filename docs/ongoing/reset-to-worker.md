# 重置时指定目标 worker，以及放弃不可达 worker 上的残留（设计）

状态：设计，待评审，未开工。范围：两件事，都不改变“放置只写一次、永不更换”和“释放只由权威证据证明”：

1. 管理员重置某个 Assignment 时，可以指定新一代放到哪台 worker，或避开哪台 worker。
2. 当旧一代所在的 worker 不可达、永远给不出释放证明时，管理员可以**确认残留**，让这个 Assignment 继续往前走，但旧一代**永远不会被当作已释放**。

登记与退役 worker 本身见[动态 worker](dynamic-workers.md)。

## 1. 现状（已核对代码）

重置是一个持久请求，不是同步操作：

| 步骤 | 事实 | 位置 |
| --- | --- | --- |
| 受理 | 管理员的重置**不检查配额**（`if !admin { resetQuota }`），状态直接是 `pending`；选手的重置检查次数与冷却，对抗赛要审批 | `adapter/postgres/reset_requests.go` `Admit` |
| 计数 | 配额只统计 `started_at` 非空的请求（任何人发起的），所以管理员的重置一旦开始，会计入该队后续的已用次数和冷却起点 | `resetQuota` |
| 执行 | `running`：环境先暂停清理。**只有同时满足三条才提交新一代**：该 Assignment 没有任何未完成的运行操作；没有 `deregistered_at IS NULL` 的接入租约；旧一代的 `suspend` 意图已成功 | `reset_recovery.go` `AdvanceRequest` |
| 提交新一代 | 同一个事务里：`generation+1`、轮换 flag、分配子网、记录新一代、状态改 `rebuilding`、写事件 | 同上 |
| 放置 | 新一代的拓扑名由代次派生，创建环境前 `Place`：**上一代所在 worker 只要还能接纳就优先**，否则个数最少，同数按名字 | `core/placement/placement.go` |
| 放弃 | 只允许 `running` 的请求：请求变 `abandoned`，旧一代被隔离（`quarantined_at`），**不制造释放**；旧一代的释放意图仍在运行日志里 | `Abandon`，迁移 040 |

由此得到两个事实：

- **今天没有办法指定目标 worker。** 只能先给原 worker 设 `cordoned`（或把 `capacity` 压低），重启 `api`，再重置，让新一代重新选；这改的是全局配置，影响所有 Assignment。
- **worker 不可达时，重置会一直停在 `running`**：旧一代的 `suspend` 永远不会成功，租约永远不会注销，上面的三条永远凑不齐。`Abandon` 只让请求不再占着位置，**不会让这个 Assignment 获得新一代**。

## 2. 目标与不变量

不变量（设计不得破坏）：

- 放置只写一次；新一代是新的拓扑，重新放置一次，不是移动旧的。
- 释放只由匹配的 Run 完成加权威的空库存，或权威目录里的缺失来证明；“看不到”不是“已释放”。
- 切换 Assignment 时原子地更新活动槽位、撤销旧租约、使旧包失效；**未确认旧 peer 已注销前不复用其地址**。
- 重置是持久请求，有受理、批准、执行；不提供同步回退；提交新一代、flag、检查点、事件在同一事务。
- 管理员的操作必须有记录：谁、何时、为什么、依据什么。

非目标：热迁移（状态会丢，和重置一样）；让选手指定 worker；自动判断 worker“死了”（由管理员确认，不由超时推断）。

## 实现中发现的、设计未写到的事实（2026-11-24）

实现时核实代码，发现仅放宽 `AdvanceRequest` 的三条前置并不够，旧代的残留还会在另外四处拦住新一代，都已处理并各有测试：

1. **重置的接入吊销屏障**：`RecoverRequests` 在调用 `AdvanceRequest` 之前先要求旧代所有 peer 在网关上确认删除（`RevokeForReset`）。worker 宕机时它永远失败，`AdvanceRequest` 根本不会被调用。现在这一屏障不等待已确认残留那一代的 peer（仍然吊销、仍不确认、地址仍被占用，周期性清扫继续重试）；暂停与归档仍等待所有 peer。
2. **reconcile 的前序操作屏障**：`recoverPriorOperations` 遇到任何一代未完成的操作就返回“已处理”，不会往下处理当前代，所以旧代的卡住操作会让新一代的 Apply 永远不开始。现在已确认残留的**更旧**一代的释放仍会被尝试（沿用日志自己的退避），但不再阻塞当前代；当前代永远不被豁免。
3. **“关闭中”标志与恢复检查**：旧代的已吊销未注销 peer 会让新一代显示为 closing，并让管理员恢复环境的检查一直报未完成；现在排除已确认残留那一代的 peer 和操作。
4. **切换时的 `suspend_pending`**：新一代提交时同时清除，否则旧代的暂停标志会一直挂在新一代上。

另外核实了设计里留到实现的那个问题：提交只对照当前代的 flag 摘要，旧代的 flag 对新一代一定是错误答案（`TestAFlagFromTheStrandedGenerationIsRejectedAfterTheCutOver`）。接入 peer 与子网下标由数据库唯一索引保护，不会被新一代复用。

## 3. 方案

### 3.1 重置时指定目标 worker

**请求**：管理员发起重置时可附带一个放置提示 `placement`：

| 字段 | 含义 |
| --- | --- |
| `mode` | `require`：新一代必须放到 `worker`；`avoid`：新一代不能放到 `worker`，也不再优先回到上一代所在处 |
| `worker` | 必须是已登记、状态为 `active` 的 worker 名（受理时校验；`avoid` 允许任何已登记的名字） |

只有管理员能带这个字段；选手的重置不能带，带了拒绝。不带就是现在的行为。

**存放**：`reset_requests` 增加 `placement_mode`、`placement_worker`（迁移 042，追加）。请求受理时写入，之后不可改（想改就放弃再发新的）。

**生效**：在 `AdvanceRequest` 提交新一代的**同一个事务**里，把提示写入 `generation_placement_hints(assignment_id, generation, mode, worker, request_id)`。`Place` 在选 worker 时按拓扑对应的代次读取这个提示：

- `require`：只考虑这一台。它不可用、已 cordon、或达到 `capacity` 时，**不退而求其次**，环境以 `placement_unavailable` 等待，直到它能接纳（与现有“没有可选 worker 时不发送任何请求”一致）。
- `avoid`：把该 worker 从候选里去掉，并忽略“上一代所在处优先”。
- 提示只对那一代有效；下一次重置不继承。
- 一旦放置记录写入就**不再读取提示**，放置记录才是权威。

**为什么这样设计**：

- 放在重置请求上而不是 Assignment 上，是因为切换 worker 只在新一代开始时有意义，请求本身已经是持久、可审计、幂等的单位。
- 提示随新一代的事务一起提交，所以不会出现“新一代已创建但提示丢了”的窗口，崩溃后恢复得到同样的结果。
- `Place` 仍然是唯一做选择的地方，没有第二条放置路径。

**配额**：管理员发起的重置本来就不检查配额，保持不变。要注意它一旦开始就会计入该队的已用次数和冷却起点（见 §1）；管理员为了换 worker 而重置，会让这个队之后少一次自助重置机会。评审时需要确认这是否可以接受，或让“管理员代为迁移”的重置不计入（需要在请求上标记，并让 `resetQuota` 排除它）。

**接口**：`POST /v1/assignments/{assignment_id}/reset-requests` 请求体增加可选的 `placement`；`GET` 的响应回显；OpenAPI 与前端表单同步。事件 `reset_requested` 的内容里带上提示。

### 3.2 放弃不可达 worker 上的残留

问题：旧一代的拓扑在一台不可达的 worker 上，**它可能仍在运行**，也可能已经没了，控制面无法知道。现有规则要求“证明”才算释放，所以无法让流程继续。

方案：增加一个**需要管理员明确确认的状态转换**，把“等待证明”改成“带着未证明的残留继续”，同时保证它**不被当成释放**。

**操作**：`POST /v1/assignments/{assignment_id}/generations/{generation}/residue`，请求体带 `reason`（必填）。也提供一次性命令，与 `issue-service-credential` 同样的路径。

**前置条件**（全部由事务内检查，不满足就拒绝，没有强制开关）：

1. 操作者是管理员。
2. 该代次确实没有释放证明（没有成功的 `suspend`/`destroy` 加库存证据）。
3. 该代次所在的 worker 当前**探测不通**，或其状态为 `cordoned`/`retired`。这是为了防止对一台健康的 worker 滥用：健康的 worker 应该走正常清理。
4. 该 Assignment 有一个 `running`（或已 `abandoned`）的重置请求，或其当前代次本身就是这一代。

**记录**：`assignment_generations` 增加 `residue_acknowledged_by`、`residue_acknowledged_at`、`residue_reason`、`residue_worker`、`residue_last_probe_error`（迁移 043，追加）；写事件 `residue_acknowledged`。

**效果**——只放宽“等待”，不改变“证明”：

| 对象 | 变化 |
| --- | --- |
| `AdvanceRequest` 的三条前置 | 被确认残留的那一代，它的未完成运行操作、未注销租约、缺失的 `suspend` 成功，不再计入这三条；**其他代次不受影响** |
| 新一代的放置 | 自动带上 `avoid` 提示指向残留所在 worker，避免它恢复后又被“优先回到上一代”选中 |
| 旧一代运行日志里的释放意图 | **保留**，继续按现有规则重试 |
| 旧一代的 `released`、`quarantine_cleared_at` | **不改**，仍是未释放、仍被隔离 |
| 子网分配 `assignment_subnets.released_at` | **不改**：这个下标在证明释放前一直被占用，新一代用新的下标 |
| 接入租约 | **不改**：`deregistered_at` 仍为空，地址不复用；撤销在 worker 回来后继续重试 |
| 该 worker 的负载计数（`liveLoad`） | 继续计入（它确实可能还占着资源） |

**自动解决**：worker 恢复后，现有的重试会让旧一代的释放得到权威证明，这时残留自动解除（写入 `quarantine_cleared_at`，事件 `residue_resolved`），不需要管理员再操作。如果 worker 永远不回来，残留永久存在，并且：

- 在 `runtime` 视图、管理页和 `doctor` 里持续显示；
- 阻止该 worker `retired`，除非退役命令显式声明“带残留退役”，并把残留逐条写进退役记录。

### 3.3 两者合起来的典型场景

| 场景 | 做法 |
| --- | --- |
| 某队环境启动失败，worker 正常，想换一台 | 管理员发起重置并带 `placement={mode: avoid, worker: 原 worker}`（或 `require` 另一台）；旧一代正常清理，证明后新一代放到另一台 |
| worker 宕机，上面有若干队伍的环境 | 逐个 Assignment：确认残留（带原因）→ 重置（自动 `avoid` 宕机的 worker）→ 新一代放到存活的 worker；宕机的 worker 修好后残留自动解决 |
| worker 永久报废 | 同上；最后 `cordoned` 并带残留退役；残留永远在记录里 |

## 4. 风险与限制（必须写进操作指南）

1. **旧环境可能还在运行**：确认残留不等于它被停掉了。它可能还持有接入、仍能被访问。新一代的 flag 已轮换，旧 flag 不再对应新一代的奖励；但旧环境上的观测证据仍会归在旧一代。需要确认的是：已轮换的旧 flag 在旧一代上的提交是否一律被拒绝（实现时用测试核实，而不是假设）。
2. **状态丢失**：和任何重置一样，选手在旧环境里的状态不会带到新环境。
3. **记录不是证明**：管理员的确认只证明“管理员决定继续”，不证明资源已不存在；所有显示和报表必须写“未证明释放”，不能写“已释放”。
4. **子网下标和地址会被长期占用**：宕机 worker 上的残留会占着子网下标；大量残留会耗尽下标。`doctor` 需要报告被残留占用的数量。
5. **滥用面**：前置条件 3 只允许对探测不通或已 cordon/退役的 worker 确认；探测短暂抖动时管理员可能误确认，所以确认必须带原因，并留下最后一次探测的错误作为依据。

## 5. 考虑过、没有采用的方案

- **直接改 `runtime_placements`**：违反放置不可变；旧 worker 上的资源会变成没人认领的孤儿。
- **按超时自动放弃**：把“未知”当成“失败”，违反“未知保持未知”；worker 只是网络抖动时会造成重复环境。
- **让 `Abandon` 同时放行新一代**：它现在只让请求停止等待，调用者（选手也可能涉及）并不理解它会放弃证明；把两件事分成两个明确的操作更安全。
- **只加 `cordoned` 后重置**：就是今天的做法，要重启 `api` 且影响全局。

## 6. 影响范围

| 区域 | 改动 |
| --- | --- |
| `migrations/` | 042 `reset_requests` 放置提示与 `generation_placement_hints`；043 `assignment_generations` 残留字段（都追加，不改历史迁移） |
| `adapter/postgres` | `Admit` 接收并校验提示；`AdvanceRequest` 写提示并改三条前置；新的 `AcknowledgeResidue`；`Place` 读提示 |
| `app/placement`、`core/placement` | `Choose` 增加提示参数（`require`/`avoid`） |
| `adapter/httpapi`、OpenAPI、前端 | 重置请求的 `placement`；残留确认接口与表单；运行视图显示残留 |
| 文档 | `competition.md`（重置与放弃）、`boundaries.md`（未证明释放的状态）、`operations.md`（改写“换 worker”一节，并纠正配额描述）、`distributed-runtime.md` |

## 7. 验证计划

- 单元：`Choose` 对 `require`/`avoid` 与 cordon、capacity、不可用的组合；提示只对一代有效。
- PostgreSQL 集成：提示与新一代同事务提交（崩溃点注入）；残留确认的每个前置条件的拒绝路径；确认后其他代次仍受三条前置约束；确认**不**改变 `released`、`quarantine_cleared_at`、子网 `released_at`、租约 `deregistered_at`；worker 恢复后自动解决；并发确认与重置。
- 变异检查：让残留确认顺带标记释放、让提示被下一代继承，对应用例必须失败。
- 真实栈（多宿主失败场景，扩展 `e2e-multihost-failures`）：①带 `avoid` 的重置把环境换到另一台 worker；②杀掉一台 worker 虚机，确认残留，新一代放到存活的 worker，重新启动虚机后残留自动解决。按约定在功能全部完成后统一跑一次。

## 8. 已决定的问题（2026-11-24，采用设计中的建议）

| 问题 | 决定 |
| --- | --- |
| 管理员为迁移而发起的重置是否计入自助重置次数与冷却 | 不计入：请求上带标记，`resetQuota` 排除它 |
| 确认残留是否提供“强制确认” | 不提供：前置条件 3 保留，否则它会变成通用的绕过 |
| 确认残留后旧环境仍在运行 | 依赖 worker 恢复后现有的释放意图重试销毁；实现时验证恢复后的顺序，并用测试核实旧 flag 在旧一代上的提交一律被拒绝 |
| 选手是否看到“环境已迁移” | 只显示新的接入包，不暴露 worker 名 |
| `avoid` 多台 worker | 只允许一台 |

## 9. 实现拆分

1. **重置带放置提示**（`require`/`avoid`）【后端已实现，迁移为 041；前端表单与命令行入口未做】：`Admit` 校验、`AdvanceRequest` 同事务写提示、`Place` 读取、OpenAPI 与前端表单。独立于 D1，先做。
2. **残留确认**【已实现，迁移 043】：迁移 043、`AcknowledgeResidue`、三条前置的放宽、自动解决、运行视图显示。
