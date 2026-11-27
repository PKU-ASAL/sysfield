---
title: 僵尸执行授权让拓扑销毁永久无法开始
description: 一次 host 侧“找不到执行结果”的失败留下一条永不停止的执行授权，之后同一拓扑的每次销毁都在申请授权时被 409 拒绝，而 run 要靠 30 分钟租约超时才结束。
---

# 2026-11-27 僵尸执行授权让拓扑销毁永久无法开始

- 状态：授权滞留的机制已完整定位并有证据；`StartRun` 失败的具体步骤未证实；未做任何代码修复；生产上 4 个拓扑仍处于该状态，未处置
- 影响：一场活跃比赛中 3 个队伍各有一道旧题的环境无法销毁（三个拓扑下共 51 个容器仍在 worker 上，含各自先死的那个已退出容器），清理自 2026-11-24 起以每约 41 分钟一轮的节奏无限重试。三个队伍当前都有另一个激活的环境，选手没有被阻塞；代价是资源占用与管理端持续显示“需要处理”
- 首次发现：2026-11-26 排查比赛 `cf-a051d63302adc741` 的 `suspend_pending` 环境时发现
- 组件：Sysbox（执行授权 `Issue`、agent 处理 `run_assigned`、快照）；sysfield-match（把 `lease_expired` 归为 `unknown` 并无限重试，不会升级）
- 回归入口：待补，见“回归”

## 期望行为

1. 一个拓扑的销毁在**没有真正开始执行**的情况下失败，应当立刻把 run 标成失败并带上原因，而不是让它停在 `running` 等租约超时。
2. 一条已过期、且 host 侧没有任何执行痕迹的执行授权，不应永久阻止同一拓扑的新授权。授权的“停止”需要 host 的签名回执是正确的约束，但**回执永远不会来**的情形需要一条有证据的回收路径。
3. 单个拓扑的持久记录不应随失败重试无限增长。

## 先说结论

这三个队伍并非因为同一个原因卡住，也不是单一缺陷造成：

- 它们的**起点**是节点容器先于清理退出（两个 OOM、一个自行退出）。这一段已由 Sysbox PR #130 修复，并已在 2026-11-26 热更新到 worker，升级后 `observation_unknown` 不再出现。
- 升级后三条都持续 `lease_expired`，原因是**另一个独立缺陷**：每个拓扑留有一条永不停止的 `run_destroy` 授权，新授权申请被 409 拒绝。本报告主要记录这一条。
- 这条授权**为什么**会留下（host-supervisor 为什么对这次动作 “outcome not found”）**没有查清**，见“未解决的问题”。

## 时间线

时间为 UTC。三个队伍的旧题都是“队伍切换到另一道题”时被平台 suspend 的；这是每个队伍都会做的正常操作，整场比赛 suspend 过 80 个环境，75 个一次成功释放。

| 时间 | W2-office（worker-02，L5-office-intranet） | W2-logistics（worker-02，L3-logistics-recovery） | W1-logistics（worker-01，L3-logistics-recovery） |
| --- | --- | --- | --- |
| 环境建好 | 11-23 13:26 | 11-24 07:44 | 11-24 11:17 |
| 节点容器先死 | 11-24 02:03，`backupdb` 自行退出（exit 0，非 OOM） | 11-24 08:00、10:23、15:50，多个容器被 cgroup OOM 杀（含 1 GiB 限额的 `catalog`，exit 137） | 11-24 15:25、15:43，`restore`（`sshd`）等被 OOM 杀 |
| 队伍切题，首次 suspend | 11-24 02:33 | 11-25 03:27 | 11-24 23:49 |
| 首次失败 | `observation_unknown` | `observation_unknown` | `observation_unknown` |
| 最后一次写入账本 | 11-24 14:16 | 11-25 19:37 | 11-25 15:35 |
| 授权滞留的那次失败 | 11-24 14:27:32，`host effect outcome not found` | 11-25 19:48:01，同上 | 11-25 15:46:26，同上 |
| 首次 `lease_expired` | 11-24 14:57 | 11-25 20:18 | 11-25 16:16 |
| 此后 | 每约 41 分钟一轮，每轮 1800–1830 秒 | 同左 | 同左 |

两个 OOM 的队伍对应 [2026-11-25 worker 节点 OOM](2026-11-25-worker-node-oom-destroy-blocked.md) 中记录的两套 L3 拓扑：内核日志中的容器 ID（`202e2513…`、`9e9661ce…`）与该文档一致。W2-office 的触发是节点自行退出，对应 [2026-11-24 节点退出](2026-11-24-node-exit-blocks-destroy.md)。

2026-11-26 06:03–06:09 UTC 热更新（控制面到 `d58560e6`，两台 worker 的 Sysbox 到 `11972365`）发生在以上全部之后。升级前后三条的失败形态没有变化，所以**这次升级既不是诱因，也没有修好它们**。

## 症状

- 管理端：三个旧题 assignment 长期 `suspend_pending`，运行位置显示 `lease_expired`，重试 120–140 次。
- worker：旧题拓扑下各剩 16、19、16 个容器（含各自先死的那个 Exited 容器）。
- 数据库：销毁 run 每次领取后 `updated_at` 就不再变化，30 分钟后被标成 `lease_expired`。账本一次都没有被写入。
- 日志：agent、host-supervisor 容器日志**全是空的**；API 日志只有一行 `command event … status=failed`，不含原因。真正的原因只存在于 `sysbox_agent_commands.data.error`。

## 根因

按层归因。每层标注证据等级：**[证据]** 直接观察或读到源码，**[推断]** 与证据一致但没有直接验证。

### 直接故障：僵尸执行授权挡住新授权 [证据]

`ExecutionGrantRepository.Issue`（`sysbox/pkg/persistence/execution_grant.go:225`）在发放授权前遍历现有授权。对**范围重叠**且**未 stopped** 的授权：若与本次请求是同一个授权且仍有效则复用，**否则一律返回 `ErrConflict`**（同文件 257–268 行）。API 把 `ErrConflict` 翻成 HTTP 409（`pkg/api/handler_agent.go:350`）。

三个拓扑各留有一条 `state=active` 的 `run_destroy` 授权，没有停止回执，且早已过期：

| worker | 拓扑（后缀） | 授权 epoch | 授权来自的命令 | 命令结局 | 授权过期时间 |
| --- | --- | --- | --- | --- | --- |
| worker-02 | W2-office 旧题 | 363 | `run-136cc59f…` | `host effect outcome not found` | 11-24 14:27:56 |
| worker-02 | W2-logistics 旧题 | 582 | `run-fda63e26…` | 同上 | 11-25 19:48:27 |
| worker-01 | W1-logistics 旧题 | 406 | `run-69abb1f0…` | 同上 | 11-25 15:46:52 |

此后该拓扑每次销毁都是新的 command、新的 action，`sameGrant` 不成立，与旧授权范围重叠，于是 409。

授权只有收到 host-supervisor 签发的停止回执才会变成 `stopped`（`persistence/execution_grant.go:524`）。而这三次失败的最终错误是 `outcome not found`。**它不是根因，而是被掩盖的第二个错误**（见下节“成因：被掩盖的第二个错误”）：host 账本里确实没有该 epoch 的记录，没有东西可停，也就没有回执可签。授权与回执互相等待，形成死锁。

全部 `execution-grant … 409 Conflict` 的 run_assigned 失败命令：worker-02 上 123 条（11-24 15:08 起）、worker-01 上 100 条（11-25 11:32 起），均为 2026-11-26 23:00 UTC 前后的计数且仍在增长。

### 成因：被掩盖的第二个错误 [证据]

2026-11-27 的补充只读调查（源码加生产证据）进一步查清了 `outcome not found` 的来路：

1. **账本完好，没有失败 epoch 的任何记录。** 四个失败授权（三条销毁 epoch 363、406、582，一条 apply epoch 367）各自拓扑的 host 账本文件都存在且内容连贯，但没有一个含失败 epoch 的 outcome。账本按拓扑 UID 的 sha256 命名，位于 `HostSupervisor.Root/runs`（`supervisor_cmd.go:108`），宿主 `/data/sysfield-worker/sysbox-host` 绑定挂载进容器，`pkg/effectgate` 内没有淘汰或截断逻辑，容器重建不会丢。
2. **不是 boot id 不一致**：失败授权的 boot id 都等于当时 host 的 boot id；不一致会得到 `ErrInvalidExecutionGrant` 而不是 NotFound（`execution_grant_signature.go:59`）。
3. **不是 host 重启或被 OOM 杀**：两台 worker 自 2026-11-19 21:12 只开过一次机，dockerd 只在 11-20 13:01 重启过，内核 OOM 记录里没有 sysbox 进程。
4. **这条错误是第二个错误。** `awaitHostRun`（`pkg/agentexec/host_run_relay.go:36`）先调 `StartRun`；它失败且上下文仍存活时，再调 `ObserveRun` 看“丢了回复的启动是否其实成功”。`StartAsync` 在写账本前就失败时，`ObserveRun` 读不到记录，返回 NotFound，`fail` 只上报这个 Observe 错误，**原始的 `StartRun` 错误被丢弃**。
5. **失败后没有东西封存授权。** `fail` 调用 `client.CancelRun` 并忽略返回值；`RunCoordinator.Cancel`（`pkg/hostsupervisor/run_async.go:547`）对没有活动执行的动作只做 `ReadRun`，账本里没有就返回 NotFound，既不封存授权也不写停止回执。授权于是停在 `active`。

**仍未证实**：`StartRun` 究竟是哪一步失败。`StartAsync` 在 `ReserveRun` 之前可以失败的步骤有 `verifyHistorical`、`ValidateRunGrant`、`VerifyExecutionGrant`、`PrepareRun`，以及 `reserveRun` 内向控制面 API 发 HTTP 请求的 `authorizeRun`（对传输错误重试，409 映射为 `ErrGrantObsolete`）。每次从确认到失败 3.7–5.1 秒，吻合某个阻塞调用，但没有记录说明是哪一步：原始错误从未被保存，Sysbox 容器日志又在 2026-11-26 06:08 被重置。下次发生时读 host 容器日志里的 `host authority check failed`（`authority.go:112`）和同一秒 API 日志里 `/execution-grants/authorize` 请求，可以区分这些候选，这是只读操作。

### 放大故障一：授权申请失败不会结束 run [证据]

agent 处理 `run_assigned` 的顺序是 claim → 启动租约续期 → 向 API 申请 execution-grant → 交给 host-supervisor（`sysbox/pkg/agentexec/agent.go:373` 起）。申请授权失败时只执行 `emit("failed", "host supervisor run failed", err)` 并返回（同文件 392 行），**不会结束 run**。

2026-11-26 16:28:30–16:28:57 的一次实时观察：销毁 run 被领取后 1 秒内 agent 上报 `run_assigned … failed`，命令行 0.4–2.8 秒内落为 `failed`；而 run 一直是 `running`，`updated_at` 停在领取时刻，检查点 0 条，host-supervisor 没有子进程，`tasks/runs` 没有新文件。run 要等 `markExpiredLeases`（`pkg/api/jobs.go:422`，租约默认 30 分钟，`jobs.go:58`）才变成 `lease_expired`。

因此“销毁每次跑满 30 分钟”并不是在干活，而是在等一个本该立即结束的 run 过期。

### 放大故障二：失败原因没有出口 [证据]

- agent 容器日志文件 0 字节，host-supervisor 近 3 小时无日志。
- 事件表 `sysbox_agent_command_events` 为空表（0 行），API 的 `RecordCommandEvent` 只打日志并写内存 registry。
- 409 的具体原因只出现在命令行的 `error` 字段，排查者看日志会得出“没有错误”。

### 放大故障三：快照没有自动淘汰，账本持续增长 [证据]

`Operation.Execute`（`pkg/runtime/operation.go:198`）在每次操作前调用 `Snapshot("before destroy …")`；`stateBackend.Snapshot`（`pkg/persistence/snapshot.go:28`）把整个聚合序列化后存进同一行的 `Snapshots`。

Sysbox 有保留机制：`planSnapshotRetention`（`pkg/persistence/snapshot_retention.go`）与 `retention-plan`、`retention-apply` 两个管理员接口，会保护未解决的 journal、未完成的工作流与有还原回执的快照。**缺的是触发**：`pkg/` 与 `cmd/` 内没有任何代码构造 `SnapshotRetentionPolicy`，只能人工调用。因此在持续失败的拓扑上，快照只增不减。

实测三个异常账本：

| 队伍 | snapshots 条数 | snapshots 体积 | 占聚合的比例 |
| --- | --- | --- | --- |
| W2-logistics | 97 | 47 MB | 99.5% |
| W1-logistics | 92 | 45 MB | 99.5% |
| W2-office | 73 | 33 MB | 99.5% |

对照：同一台 worker 上其余拓扑的 snapshots 为 1 条、约 1 KB。W2-logistics 的 97 份快照只有 2 个不同的 digest。这些快照集中产生在授权滞留之前，即 `observation_unknown` 阶段每约 11 分钟重试一次的那段时间。

### 恢复缺口（sysfield）与告警没有出口 [证据]

`lease_expired` 被 sysfield 归为 `unknown`（`services/match/internal/app/reconcile/runtime_ports.go:113`）。`unknown` 的设计是只观察、恢复，不放弃，所以控制面每约 41 分钟（30 分钟租约加最长 10 分钟的退避）重新提交一次，不会被“确认残留”放行（该规则只接受连续 `needs_operator`，见[上一份事故](2026-11-26-unadmitted-topology-blocks-suspend.md)）。这个保守是有意的。

**诊断并不缺，告警也不缺，缺的是把告警送到人手里。**

- `DiagnoseRuntimeOperation`（`runtime_diagnosis.go`）在 `Retry >= 5` 时无论错误类别都报 `needs_recovery`。2026-11-27 在生产库按同一规则核对：这三个旧题与另一个 `state_conflict` 的 assignment 都是 `needs_recovery`，重试 138–204 次。
- Prometheus 规则 `sysfieldRuntimeOperationBlocked`（`deploy/config/prometheus/runtime-alerts.yml`）自 **2026-11-25 07:35 UTC** 起持续触发，取证时已超过 41 小时。
- 生产 Prometheus 的 `alertmanagers` 为 0：`prometheus.yml` 没有 `alerting:` 段，宿主上没有 Alertmanager 容器，Grafana 只配了 `datasources`，没有联络点。

所以三个队伍的清理从 11-24 起失败、告警 11-25 起就响了，**没有任何人被通知**。

## 调研过程

只读为主。下面按顺序记录做了什么、得到什么、排除了什么，以便复查。

### 1. 确认三条不是同一种失败

控制面 `assignment_runtime_operations` 按错误分组：三条的首批失败都是 `observation_unknown`（W2-office 11-24 02:33，W1-logistics 11-24 23:49，W2-logistics 11-25 03:27），之后转为 `lease_expired`。与 T-unbuilt 的 `state_conflict`（Sysbox 账本 `serial = 0`，旧题从未建成）完全不同：这三条的账本 `serial` 为 45–52，有真实资源，容器也真实存在。

### 2. 先排除“队伍被挡住”的假设

早期我曾判断这些队伍进不去环境，**这是错的**。比赛每队同时只允许 1 个激活环境（`max_active_per_team = 1`），三个队伍在旧题被 suspend 的同时都已切到另一道题，当前各有一个 `active/ready` 的环境。受影响的是被切走的旧题，不是选手当下在用的环境。

### 3. 排除“账本太大导致销毁卡在提交”

起初假设：快照膨胀 → 账本几十 MB → 每次提交很慢 → 销毁跑满租约。逐项测量后**不成立**：

| 测量 | 结果 |
| --- | --- |
| 在本机用取回的真实 47.7 MB 账本做 `json.Unmarshal` | 约 235 ms |
| 回写 `json.Marshal` | 约 84 ms |
| 数据库整行 UPDATE（临时表，不碰真实表）大行 / 小行 | 约 820 ms / 1–2 ms |
| 对比：成功的销毁平均耗时 | 66 秒 |
| 销毁运行期间，该聚合行的 `xmin` 前后 | 25 分钟内**一次都没变** |

账本很大确实让每次读写慢了约 500 倍，但读写一次不到 1 秒；销毁一次要几十次提交，量级是几十秒到几分钟，而不是 30 分钟。更决定性的是：销毁运行的 25 分钟里账本**零写入**，说明它根本没走到提交那一步。账本膨胀是放大器和独立缺陷，**不是**“销毁跑不完”的原因。

另见一个次要观察：`sysbox serve` 与 `host-supervisor` 持续占用约 50%、74% 个核。CPU 剖析（`perf record`，用与生产二进制 sha256 相同的本机构建解析符号）显示约 80% 样本在 `encoding/json`，调用方是 `persistence.decodeAggregate`（22%）、`sqlBackend.updateDecoded`（12%）、`controlstore.LoadRuns`（8%）。这是全拓扑共享的开销，无法归因到这三条，也不能解释 30 分钟的空转。

### 4. 排除“外部资源卡住”

在三个销毁运行期间观察 worker-02：

| 候选 | 结论 |
| --- | --- |
| 数据库锁等待/长事务 | 无（`pg_locks` 无未授予锁；`idle_in_transaction` 仅毫秒级；`statement_timeout`/`lock_timeout` 均为 0） |
| Docker 无响应 | 无（列出 272 个容器 0.045 秒） |
| 不可中断睡眠（D 状态）进程 | 无 |
| host-supervisor 有挂住的子进程 | 无（销毁运行期间它没有任何子进程） |

### 5. 发现“领取之后没有任何动作”

对 host-supervisor 做 5 秒进程追踪，它每 5 秒新建约 546 个进程，几乎全是对各网络命名空间执行 `nft list ruleset`（周期性策略观察，非本销毁）。而当时那个 running 的销毁 run：`tasks/runs/` 下没有以它命名的文件或执行锁、host-supervisor 没有对应子进程、run 的 `updated_at` 停在领取时刻。结论：run 被领取之后 host 侧没有任何动作。

### 6. 实时抓取一次领取（决定性观察）

编写只读观察脚本，等待下一次销毁被领取，随后 25 秒内每隔几秒采样 run 状态、检查点数、host-supervisor 子进程、`tasks/runs` 新文件，并对 agent 做 `strace`（仅调用名与目标地址，不抓载荷）。2026-11-26 16:28:30 抓到 W2-office 的一次：

- 领取后 1 秒，API 日志出现 `run_assigned … status=started` 紧接 `status=failed`；
- run 在整个 27 秒窗口内保持 `running`、`updated=16:28:30` 不变；
- agent 连接了 `host.sock` 与 API（`10.21.1.15:39876`），共约 80 次写。

这一步把假设从“销毁慢”改成了“销毁根本没开始，失败也没写回 run”。

### 7. 读源码找到失败原因的存放位置

读 `agentexec/agent.go` 的 `run_assigned` 分支确认失败只结束命令（见“放大故障一”）。事件表为空，改查命令表 `sysbox_agent_commands`。全库 281 条失败的 `run_assigned` 命令，错误文本分布（hex 与数字归一化后）：

| 错误 | 次数 | 时间范围 |
| --- | --- | --- |
| `POST …/commands/<id>/execution-grant: 409 Conflict` | 119（取证当时；23:00 UTC 为 123） | 11-24 15:08 → 进行中 |
| 无错误文本 | 133 | 11-20 → 进行中 |
| `host run outcome unknown: host supervisor: context deadline exceeded` | 23 | 11-24 13:55 → 11-25 19:37 |
| `…/runs/<id>/claim: 409 Conflict` | 2 | 11-25 |
| `host … uncertain / outcome not found` | 4 | |

### 8. 读 `Issue`，对照授权表

读 `ExecutionGrantRepository.Issue` 的 6 个冲突条件（见“直接故障”），逐一核对：命令的投递租约有 30 秒，而命令从投递到失败只有 0.4–2.8 秒，所以“投递租约过期”不是原因；`hostFenceBlocks`、`maintenanceBlocks`、会话不匹配逐条核对后也不成立。最后在授权表 `sysbox_execution_authority`（单行 508 KB，`grants` 里 167 条 `stopped`、2 条 `active`）中找到两条 `active` 授权，范围恰好是 W2-office 与 W2-logistics 两个旧题拓扑的 `topology_uid`；对应命令的最终错误都是 `host effect outcome not found`，授权过期时间与各自的首次 `lease_expired` 只差几秒到几十秒。

### 9. 在 worker-01 上复核 W1-logistics

worker-01 上同样有 2 条 `active` 授权：一条是 W1-logistics 旧题拓扑的 `run_destroy`（epoch 406，11-25 15:46:52 过期），一条是**另一个拓扑**的 `run_apply`（epoch 367，11-25 11:07:42 过期，命令结局同为 `host effect outcome not found`）。第二条不属于本报告的三个队伍，见“未解决的问题”。

### 10. 触发条件调研：OOM 取证方法

内核日志的 `oom-kill:constraint=CONSTRAINT_MEMCG` 行包含 64 位容器 ID。把这些 ID 与各拓扑账本的文本做 join，可以把每次 OOM 精确对到拓扑，不依赖时间窗口。worker-02 内核日志从 2026-11-19 起共 259 条 cgroup OOM（0 条整机 OOM）、worker-01 共 505 条；对应的 29 个容器 ID 中账本命中了 W2-logistics、W1-logistics 的节点，W2-office 无命中。随后在现场确认 W2-office 的残留 Exited 容器是 `backupdb`，`exit=0, OOMKilled=false`，即自行退出而非 OOM。

## 证据

运行 ID、拓扑名、授权 epoch 可以保留；以下不含密钥、令牌或选手信息。

- 授权表：worker-02 `grants` 167 stopped / 2 active；worker-01 163 stopped / 2 active。三条 `run_destroy` 的 active 授权无 `stop_receipt`。
- 命令表：三条授权对应命令 `run-136cc59f…`、`run-fda63e26…`、`run-69abb1f0…` 的 `error` 均为 `host run outcome unknown: host supervisor: host effect outcome not found`。
- 实时观察（2026-11-26 16:28:30–57 UTC）：命令 `run-33be00e1…`，领取后 0.46–2.8 秒失败；对应 run 在窗口内保持 `running`。
- 账本：W2-logistics `snapshots` 97 条 47.3 MB、仅 2 个不同 digest；每条快照 492 KB，`reason = "before destroy op-…"`。
- 二进制一致性：生产 `sysbox` 二进制与本机 `sysbox:11972365` 镜像内二进制 sha256 同为 `bbb73f58…`，故 `perf` 的地址可用本机 pclntab 解析。
- 耗时对照：成功的销毁平均 66 秒；失败的销毁 25 次全部在 1800–1830 秒。

## 修复

**尚未做任何修复。** 建议分三项，均在 Sysbox，彼此独立：

1. **保留 `StartRun` 的原始错误**（Sysbox #131）。让失败原因进入落库的错误文本，这是证实“`StartRun` 在哪一步失败”的唯一办法。
   **不建议**简单地让 `run_assigned` 失败后立刻结束 run：它会让此后 host 的权威完成证据被 `CompleteRunFromHost` 拒绝，且帮不到已发放授权的僵尸情形。
2. **为“host 无执行痕迹”的过期授权提供有证据的回收路径。** 授权已过期、且 host-supervisor 的权威记录（`tasks/runs`、执行锁）证明该动作从未执行时，允许把授权收回。**必须由 host 签名的证据驱动**，不能由 API 或运维直接改状态：授权是“同一拓扑同一时刻只有一个执行授权”的屏障，手工置为 stopped 等于伪造停止回执。Sysbox 已有 `intent_disposition`、`adoption_disposition`、`gc_disposition` 一类处置接口，应先评估能否复用。
3. **快照自动触发保留。** 不新建机制，现有 `planSnapshotRetention` 已经完整；但不能放进每次 `Snapshot()` 的热路径（它对每份快照解码并校验）。建议只按元数据做“同一 digest 去重加最近 N 份”，不解码内容；N 的取值需要评审，因为这是删除取证数据。
4. **告警出口。** 提供默认关闭的 Alertmanager profile，接收渠道由运维决定。

**不得采用：** 手工把授权改成 `stopped`、手工删除授权或账本行、删除快照、在 worker 上直接 `docker rm`、为了让申请通过而停用或停止 worker。

另外，上一份事故（[从未建成的拓扑](2026-11-26-unadmitted-topology-blocks-suspend.md)）里为 sysfield 增加的“确认残留”放宽只覆盖 `needs_operator`，**不会放行这三条**；若希望管理员也能解封这类 `unknown` 卡死，需要另一个单独的设计决定，本报告不建议在没有证据的情况下扩大它。

## 回归

待补。

- Sysbox 单测：对一个已过期、无停止回执的 active 授权，新授权申请的结果；run 在授权申请失败时的终态。
- Sysbox 特权端到端：让一次销毁在 host 侧“没有执行痕迹”地失败，再发起第二次销毁，断言不会永久 409，且失败原因可从 run 上读到。
- 快照：重复失败的操作不产生重复快照；达到上限后账本体积不再增长。

这些分别证明“恢复路径存在”“失败不被吞掉”“放大器被限住”。目前没有任何一条存在。

## 未解决的问题

按重要性。

1. **`StartRun` 在写账本前为什么失败。** 机制已经清楚（见“成因：被掩盖的第二个错误”），但具体是 `authorizeRun` 的超时或 409、`PrepareRun`，还是别的步骤，没有证据。原始错误被 `fail` 丢弃，是一个独立缺陷。
2. **W2-office 为什么没有 OOM 记录。** 已确认它是节点自行退出；但它是不是和另外两条走同一条授权滞留路径，只有授权表这一条证据。
3. **worker-01 上第二条僵尸授权。** 一条 `run_apply` 授权（拓扑后缀 `4d3d696e-g0`，epoch 367，11-25 11:07:42 过期，命令同为 `outcome not found`）。我没有查它属于哪个队伍、该拓扑现在是否有容器。它说明这个缺陷**不限于销毁**，apply 路径同样会留下。
4. **没有解释为什么别的拓扑没有进入这条路径。** 整场比赛 suspend 过 80 个环境，75 个一次成功，只有 5 个永远没释放（含已修复的 T-unbuilt）。OOM 事件有数百起，但我没有验证过那些拓扑的清理结果，所以**不能**说“OOM 了但清理成功的很多”。区别在哪，没有证据。
5. **`sysbox_agent_command_events` 为什么是空表。** API 的 `RecordCommandEvent` 把事件交给 `registry.SaveCommandEvent`，我没有读这个函数，所以不知道是设计如此还是写入失败。

## 残余风险

- **关赛归档。** 比赛 2026-11-27 15:55 UTC 关闭，归档要求旧代释放有证据。这三个拓扑当前没有任何合规出口，归档大概率会被它们挡住。
- **同类僵尸授权在别处可能还有。** worker-01 已看到一条 apply 的。授权表只有 1 行，但会随历史增长（`stops` 887 条、`observations` 126 条），目前 508 KB。
- **每次读写都在搬运大账本。** 三个异常账本合计约 125 MB，且每个 `update` 都整行读出、反序列化、写回，是 `sysbox serve` 持续占用 CPU 的原因之一。
- **容器占用资源。** 三个旧题仍有 51 个容器（其中 3 个是已退出的节点），没有释放证据，不能手工删除。
- 不要为了赶在关赛前而手工改授权表、账本或删容器：这会让状态更不可解释，也不会让控制面前进。

## 相关

- [2026-11-26 从未建成的拓扑让 suspend 永久 state_conflict](2026-11-26-unadmitted-topology-blocks-suspend.md)：不同的缺陷（账本 `serial = 0`），已通过放宽“确认残留”解封。
- [2026-11-25 worker 节点 OOM 后拓扑销毁持续失败](2026-11-25-worker-node-oom-destroy-blocked.md)
- [2026-11-24 节点容器自行退出后整套拓扑销毁被拦](2026-11-24-node-exit-blocks-destroy.md)
- [卡住处置](../../runbooks/stuck-environments.md)
- Sysbox PR #130：刷新时已证明消失的 attachment 归为 NotFound。
