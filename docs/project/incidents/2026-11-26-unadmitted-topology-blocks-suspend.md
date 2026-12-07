---
title: 从未建成的拓扑让 suspend 永久 state_conflict
description: 一次 apply 75 次收敛超时、Sysbox 从未提交状态，随后 reset 的清理把“证明不了”当成“未知”永久重试。
---

# 2026-11-26 从未建成的拓扑让 suspend 永久 state_conflict

- 状态：根因已定位；管理员出口已修（放宽“确认残留”的资格，见下）；“从未建成的拓扑按缺席结算”尚未做；上游 apply 收敛问题未查清
- 影响：一场活跃比赛中 1 个 assignment 的清理永久卡住；该 assignment 无容器、无资源占用；不阻塞同队的其他 assignment
- 首次发现：2026-11-26 排查该场卡住环境时发现；现象自 2026-11-25 11:57 UTC 起持续
- 组件：sysfield-match（reconcile 的 suspend 结算路径）；Sysbox（清理回执对从未建成拓扑的判定）
- 回归入口：`TestReleaseNeedsOperatorOnlyAfterRepeatedOperatorAnswers`（reconcile）；`TestAnAnsweringWorkerWithAStuckReleaseLetsTheResetMoveOn`、`TestAnAnsweringWorkerWithAnOrdinaryRetryStillKeepsTheResetWaiting`（`make test-db`）

## 期望行为

一个从未成功应用的拓扑——Sysbox 没有持久状态、没有资源、没有容器——不应被当作“需要销毁的旧环境”。清理应当能证明“它从未存在”并按缺席结算；把“证明不了回收干净”当成“未知”而永久重试，是恢复缺口。

清理回执要求拓扑有成功提交的状态（`serial > 0`）本身是正确的：不能为没建成的东西伪造回收证明。

## 时间线

时间为 UTC。

| 时间 | 事实 |
| --- | --- |
| 2026-11-20 13:03:20 | assignment 入队（`enrolled` → `queued`） |
| 2026-11-20 至 11-25 | apply 共尝试 75 次，最终以 `convergence_deadline_exceeded` 结束；Sysbox 从未提交该拓扑的状态 |
| 2026-11-25 11:47:25 | 就绪期限到，assignment `gone` → `failed`（`failure_class=timeout`） |
| 2026-11-25 11:56:31 | 重置请求创建（`reset-bd1394a…`） |
| 2026-11-25 11:56:35 | 重置开始清理旧代 |
| 2026-11-25 11:56:37 | apply 以 `convergence_deadline_exceeded` 结束（`handed_off`） |
| 2026-11-25 11:57:16 起 | 每轮 suspend 以 `state_conflict` 失败；退避后约每 10 分钟一次，持续到发现时 |

## 症状

- 管理端运行视图：该 assignment 长期 `suspend_pending`，诊断停在 `needs_recovery` / `needs_operator`，每一次重试都是 `state_conflict`。
- 该拓扑在 worker 上 **0 个容器、0 个资源**；同队的其他 assignment 环境正常。
- 容易误判的一点：这场比赛每支队伍有 **8 个 assignment**（每个场景修订一个），而拓扑名只由 `campaign + team + 场景修订 + 代` 派生，**不含 assignment**。同一支队伍因此存在多个拓扑（修订 0–7 各一个），排查时很容易把**另一个 assignment 的健康环境**误认成“这条的残留”。本次排查初期就发生过这个误判。

## 根因

**直接故障（Sysbox，行为正确）。** 清理回执要求聚合记录有成功提交的状态：`pkg/persistence/cleanup_proof.go` 中 `a.Serial <= 0` 直接返回 `ErrConflict`，错误文本为 `repository conflict: missing persisted state cannot prove cleanup`。从未收敛的 apply 只留下 `serial = 0` 的聚合存根，所以永远不会给出回执。

**放大故障（sysfield）。** suspend 的缺席结算 `resolveAbsentRelease`（`services/match/internal/app/reconcile/absent_release.go`）只处理**没有 `external_ref`** 的操作；这次 apply 留下了 run 引用（`request-d3cd618a…`），因此“按缺席结算”从不触发。归档路径为此专门有 `abandonUnadmittedApply`（`durable_archive.go`），但它只处理 `intent = apply` 且状态为 `pending`，不覆盖 suspend。

**恢复缺口（sysfield）。** `state_conflict` 被映射为 `needs_operator`（`runtime_ports.go` 的 `errorClassByCode`）。循环每轮重放同样的 Destroy：既不会升级成可执行的人工诊断，也没有“该拓扑从未存在”的判定入口，于是永久重试。

**上游（未查清，独立跟踪）。** apply 的 75 次尝试全部 `convergence_deadline_exceeded`，即环境本身从未建起来。时间窗口与 2026-11-24 的 worker OOM 事故重叠。假设是 worker 资源不足或场景启动过慢，但**没有证据确认**，需要单独排查。

## 证据

- `assignments`：`assign-e8a0697d66073a44`，比赛 `cf-a051d63302adc741`，场景修订 `sha256:59adc3a2…`（该场 8 个修订中的 ordinal 3）。
- 拓扑：`cf-cf-a051d63302adc741-t-3af26038…-ce28547f-g0`。拓扑名的 8 位后缀是场景修订 id 的 sha256 前 8 位（`DeriveTopologyName` / `ShortRevisionID`），不是重试或放置的哈希。
- `assignment_events`：`enrolled`→`queued` 于 11-20 13:03:20Z；`gone`→`failed(timeout)` 于 11-25 11:47:25Z；`failed`→`converging(reset_requested)` 于 11-25 11:56:31Z。
- `assignment_runtime_operations`：`intent=apply, attempts=75, status=handed_off, last_error=convergence_deadline_exceeded, external_ref=request-d3cd618a…`；其后 `intent=suspend` 每轮 `status=failed, last_error=state_conflict`。
- worker 侧：`sysbox_lifecycle_aggregates` 该拓扑 `serial = 0`、`state.resources` 为空；`sysbox_runs` 失败原文 `repository conflict: missing persisted state cannot prove cleanup`。按**完整拓扑标签**统计，该拓扑在两个 worker 上都没有运行中的容器（0 个）。
- 对照（务必注意）：同队修订 1 的 assignment 仍为 `active/ready`，其拓扑 `…-ec0b1215-g0` 有 `serial = 43` 与 15 个容器（全部在该拓扑下）。它是**另一个 assignment 的健康环境**，不是本事故的残留，任何清理都不应触碰它。
- 排查陷阱：拓扑名后缀只是场景修订的哈希，**同一场比赛所有队伍的同一修订共享这个后缀**。按后缀 grep 容器会命中所有队伍（本场约 70 余个），必须用完整拓扑名统计。

## 修复

分两步，这一步只做第一步。

**第一步（本次，只改 sysfield）：给管理员一个权威出口。** “确认残留”原先只在 worker 不应答、已停用或不在登记里时放行；本事故里 worker 完全健康，只是这一代永远给不出释放证明，管理员没有合法入口，只能靠人为让 worker 不应答来绕过闸门。现在，该代的释放连续返回 `needs_operator`（最近至少 3 次已结束的尝试都是，且没有成功）也放行：

- 判定是纯函数 `reconcile.ReleaseNeedsOperator`，与运行视图的 `needs_recovery` 诊断同源，不另立标准；只看**该代自己**的释放历史，进行中的重试不计入，任何其他错误类别（`unknown`、`retryable`）都会打断连续计数，成功过则不算卡住。
- 仍然要求有一个正在等待该代清理的重置，仍然只有管理员能调用并必须填原因。
- 旧代**不标记释放**：子网、接入 peer、隔离仍被持有，释放继续重试，只有 worker 的证据才能把残留标为已解决。
- 证据 `residue.probe` 同时记录“worker 仍在应答”和释放卡住的原因。

**第二步（待做）：让“从未建成”成为可被证明的结论。** 建议在 reconcile 的 release 结算中承认从未被采纳或从未收敛的 apply：当 worker 的权威目录证明该拓扑从未存在（账本无持久状态、现场无容器无资源）时按缺席结算，且不对从未产生状态的拓扑下发 Destroy。**两个条件必须同时成立**：账本为空而现场有容器的情形绝不能按缺席处理。

不得采用的做法：伪造清理回执、跳过 `serial` 检查、手工修改数据库或删除聚合行、为了通过闸门而停用或停止 worker。

上游的 apply 收敛问题应单独立项：75 次 `convergence_deadline_exceeded` 说明环境构建本身不可靠，与清理卡住是两个问题。

## 回归

已有（第一步）：

- `TestReleaseNeedsOperatorOnlyAfterRepeatedOperatorAnswers`：连续 3 次 `needs_operator` 才算卡住；进行中的重试不计入也不打断；`unknown`/`retryable` 打断；成功过不算；只有释放类意图计数；十次 `lease_expired` 不算。
- `TestAnAnsweringWorkerWithAStuckReleaseLetsTheResetMoveOn`（真实库）：worker 健康、释放被反复拒绝时确认放行，重置推进到新一代，证据同时写下两条事实，旧代**没有**被标为已释放。
- `TestAnAnsweringWorkerWithAnOrdinaryRetryStillKeepsTheResetWaiting`（真实库）：仍在正常重试的释放依然被拒绝（409 `residue_worker_answering`），重置继续等待。

两者分别证明“恢复路径在健康 worker 上也能让队伍解封”和“放宽没有变成默认出口”。

待补（第二步）：

- reconcile 单测：apply 多次 `convergence_deadline_exceeded`、Sysbox 侧无状态且现场无容器；随后请求 reset，断言不发 Destroy、按缺席结算；账本空但现场有容器时必须仍然阻断。
- 真实栈回归：受控地让一次 apply 在预算内无法收敛，再请求 reset，断言不会进入永久 `state_conflict`。

## 残余风险

- 第一步只解封队伍，账目上旧代仍是“已确认残留”，永远不会自己变成已解决；第二步做完之前，类似的从未建成拓扑都会留下这样一条。
- `needs_operator` 不等于旧代一定没有东西：`managed resources remain after destroy`、`unfinished action` 同样是这一类。放宽后管理员必须先确认现场（见[卡住处置](../../runbooks/stuck-environments.md#worker-健康但旧代永远释放不了的重置)），否则会让真有残留的环境悄悄占着资源。
- 遇到此类卡住**不要在 worker 上手工删除聚合或容器**：那会让状态更不可解释，且不会让控制面前进。
- 拓扑名不含 assignment，同一队伍多个 assignment 的拓扑只能靠场景修订区分；运行视图应展示 assignment、修订与拓扑的对应关系，减少误判。

## 相关

- [2026-11-24 节点退出后销毁被拦](2026-11-24-node-exit-blocks-destroy.md)
- [2026-11-25 worker 节点 OOM 后拓扑销毁持续失败](2026-11-25-worker-node-oom-destroy-blocked.md)
- [卡住处置](../../runbooks/stuck-environments.md)
- [Agent 指南](../../../AGENTS.md)高危路径“Archive with a never-admitted apply”
