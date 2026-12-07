---
title: 卡住处置
description: 环境创建、重置或释放卡住时：时间预算、诊断到动作、worker 不可达时的重置与人工收尾。
---

# 卡住处置

先看[诊断表](#诊断--自动动作--人工动作--证据)判断是不是在自动恢复。不要手工改数据库、不要删 journal 行、不要用 force 绕过释放证明。

## 卡住处置合同

本节回答三个问题：**一次操作最多等多久、超时后归入哪个状态、到那个状态时谁做什么。** 它把散落在控制面、Sysbox 与适配层的预算收在一处；字段与诊断值以[API 契约](../../services/match/api/sysfield.v1.yaml)与[边界文档](../concepts/boundaries.md)为准。如何读取运行视图与只读诊断工具见[资源执行与诊断](resource-shortage.md#资源执行与诊断)；真实事故的根因与回归见[事故记录](../project/incidents/README.md)。

### 时间预算与超时归宿

部署默认值以 [`.env.example`](../../.env.example) 与 [Compose](../../deploy/compose.yaml) 为准；括号内是程序在未配置时的回退值。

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

### worker 健康但旧代永远释放不了的重置

症状：队伍说“重置后一直卡在收敛中，图里显示正在关闭”。运行视图里旧一代的诊断是 `needs_recovery`，最近的错误是 `state_conflict`（或其他 `needs_operator` 类错误），重试次数很多、持续很久；**所在 worker 是健康的、其他环境正常**，所以上一节的“worker 不可达”条件不成立。

典型成因：旧代的 Apply 从未收敛（例如反复 `convergence_deadline_exceeded`），Sysbox 没有为它提交过任何持久状态，于是无法为它出具清理回执，控制面却一直把它当作需要销毁的旧环境重试。见[事故记录](../project/incidents/2026-11-26-unadmitted-topology-blocks-suspend.md)。

处置：

1. **先确认旧环境到底有没有东西**，用**完整拓扑名**（运行视图里每一代都给出）统计该 worker 上带 `sysbox.topology` 标签的容器。不要按拓扑名后缀 grep：后缀只是场景修订的哈希，同一场比赛所有队伍的同一修订共享它，会把别的队伍算进来。也不要把同一队伍**另一个 Assignment** 的拓扑当成这一代的残留：一支队伍在同一场比赛里可以有多个 Assignment。
2. 确认该代的释放确实连续返回 `needs_operator`（运行视图的 `retries`、`error_class`、`error_code`）。接口会自己再判一次：最近至少 3 次已结束的释放尝试都是 `needs_operator` 且没有成功才放行；只是 `unknown`（例如 `lease_expired`）或仍在正常重试的，一律拒绝（409 `residue_worker_answering`），要等它自己收敛。
3. 管理员确认残留，带上原因，写明你看到了什么：`POST /v1/assignments/{assignment_id}/generations/{generation}/residue`，请求体 `{"reason": "旧代从未建成（apply 多次收敛超时），worker 上无该拓扑的容器，解封队伍"}`。
4. 确认之后重置继续，新一代放到别的 worker，旧代保留为已确认残留。

**要知道的：**

- **这不是释放，worker 也没有被绕过。** 接口放行的依据是“运行时已经拒绝猜测”，不是“worker 不应答”。旧代的释放操作仍在日志里并继续重试，子网、接入 peer、隔离仍被持有，只有 worker 自己给出释放证据才会标为已解决。
- **旧代可能真有东西。** `needs_operator` 也可能来自 `managed resources remain after destroy`、`unfinished action` 这类**确实有残留**的情形。第 1 步统计到容器时，确认残留只会让队伍不再被挡住，旧容器会继续占用资源，要另行在原 worker 上处置（见下面的人工收尾步骤）；不要因为队伍解封了就忘了它。
- 证据 `residue.probe` 同时记录“worker 仍在应答”和释放卡住的原因，事后能看出当时确认的是什么。

### worker 不可达时的重置

症状：环境重置停在 `running`，运行视图里旧一代的诊断是 `awaiting_cleanup` 或 `retrying_cleanup`，所在 worker 已经宕机、断网或被撤走；旧代的暂停永远得不到证明，接入 peer 无法在它的网关上注销，重置提交新一代需要的三项条件永远凑不齐。

处置：

1. 先确认 worker 真的不可达（`./sysfield doctor`、`./sysfield worker list`、直接探测它的 Sysbox）。能恢复就先恢复，旧代会自己被清理。
2. 不能恢复时，管理员对每个受影响的 Assignment 确认残留，带上原因：`POST /v1/assignments/{assignment_id}/generations/{generation}/residue`，请求体 `{"reason": "worker-02 机房断电，预计三天后恢复"}`。接口会先探测该 worker：它仍在应答就拒绝（409 `residue_worker_answering`）；没有正在等待该代的重置、该代已被证明释放、worker 对不上，也都拒绝并给出各自的 code。
3. 确认之后重置继续：新一代放到别的 worker（回避出事的那台，或用[指定 worker 重置](resource-shortage.md#环境因资源不足迟迟起不来)里的 `placement` 指定），旧代照常保留。

**要知道的：**

- **这不是释放。** 旧环境可能仍在那台 worker 上运行：它的操作仍未完成并继续重试，接入 peer 仍登记、地址仍被占用，子网和隔离仍被持有。运行视图的 `residue` 字段记录谁、何时、为什么、当时看到了什么；`resolved_at` 只在 worker 自己给出释放证据后出现，不会因为时间过去而出现。
- 旧代的 flag 对新一代无效，旧环境里拿到的 flag 提交会被判错误。
- 选手在旧环境里的状态不会带到新环境（和任何重置一样）。
- 残留会长期占用子网下标；worker 被永久撤走时要在退役时逐条交代：先 `worker cordon`，再 `worker retire NAME --admin … --reason … --carry-residue`（见[分布式运行时](../concepts/workers-and-placement.md)）。
- 只能对不应答、已停用或不在登记里的 worker 确认；这是有意的，防止把它当作绕过正常清理的通用办法。

### 人工收尾步骤

#### 隔离网络：净空间已建、身份未写回

现象：删除返回“ownership record has no recorded incarnation”；`sysbox status` 显示未结动作，Destroy 反复失败。

1. 在所属 worker 上确认所有权记录与命名空间名（记录路径由网络名派生，`/var/lib/sysbox/networks/` 下）。
2. `ip netns list` 确认该命名空间仍存在，且不属于其他拓扑。
3. 只在该记录确实属于本拓扑、且没有其他方式证明它被替换时，手工 `ip netns delete <name>`。
4. 重新提交 Destroy；成功条件仍是空清理回执。

不要为了让 Destroy 通过而删除所有权记录或放宽坐标校验。

#### 一个节点先退出，整套拓扑的销毁一直失败

现象：控制面 `suspend` 操作反复以 `observation_unknown` 结束，每约 10 分钟重试一次，拓扑里其他容器仍在运行。**日志里看不到原因**：控制面 api、gateway 和 worker 各服务的容器日志都没有错误文本，原文只在 worker 的 Sysbox 数据库里。

1. 在所属 worker 上读 Sysbox 数据库 `sysbox_runs`（只读）：按拓扑名筛 `status=failed`，看 `data->>'op'`、`data->>'error_code'` 和 `data->>'error'`。拓扑名里的拓扑 ID 才是唯一标识；同一台 worker 上可能有名字相同的节点属于别的拓扑。
2. 若错误是 `attachment link replaced or absent: Link not found`，核对该节点保存的链接记录（生命周期聚合里该节点资源的附件）：接口索引、名字、所有权 alias，再在主机默认命名空间和该拓扑的各个网络命名空间里按这三者查找。
3. 三者都找不到，是节点退出后链接已消失，等待 Sysbox 的修复（见[2026-11-24 事故](../project/incidents/2026-11-24-node-exit-blocks-destroy.md)）；索引处出现了别的链接，则是被占用，**不要**放宽校验。
4. 在补丁上线前不要手动删除容器：Sysbox 状态仍显示存在，sysfield 依旧不认账。可以用“放弃等待”让队伍用新一代继续比赛，旧代继续隔离、释放意图保留。

#### libvirt：目录存在但没有托管记录

现象：`sysbox-lv-*` 目录存在，但没有 `.sysbox-managed.json`（崩溃早于第一次记录写入），无法归属到 owner。

1. `virsh list --all` 确认没有对应域；检查目录里的 `.sysbox-owner.json`（域名与 UUID）。
2. 不能证明归属时不要删除；把它作为未归属残留登记，按主机巡检处理。
3. 有托管记录且 `ready=false`、同 UUID 的域不存在时，正常 Destroy 会清理该目录；`ready=true` 的目录是删域后按策略保留的存储，不属于残留。

#### 提交期授权核对失败

现象：Apply 已经执行成功，但提交时的授权核对失败，控制面看到失败。

按代码路径不会卡住：Run 以失败结束，环境进入 `awaiting_cleanup`，由重建/重置/归档接手。该路径的真实链路覆盖情况见[运行架构收尾](../project/roadmap.md#运行架构收尾)。
