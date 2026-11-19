# 2026-11-19 worker 容量准入被误判为 payload 冲突

- 状态：已修复；回归已加入
- 影响：部署级验收中第三支队伍的第三套环境一直停在 `preparing`，重建预算被耗尽
- 首次发现：2026-11-19 09:20（UTC+8）
- 组件：sysfield-match 的 Sysbox 适配层；部署 lab 容量
- 回归入口：`make e2e-worker-admission`；`services/match/internal/adapter/sysbox` 与 `app/reconcile` 单测

## 期望行为

worker 在创建 Run 之前因为资源不足拒绝接纳，是**暂时的调度条件**，不是请求本身有错。控制面必须保留同一个不可变请求并重试；只有同一幂等 key 绑定了不同请求，或已被证明的收敛失败，才可以进入阻塞、重建或人工处置。

## 时间线

时间为北京时间。

| 时间 | 事件 |
| --- | --- |
| 09:20:34 | 第三队激活第三题；worker 在创建 Run 前返回 409 `capacity admission rejected: worker-b:capacity_cpu_insufficient` |
| 09:20:34 | 适配层把所有 409 映射为 `apply_payload_conflict`；apply 置为 `blocked`，随后交给重建 |
| 09:20–09:36 | 拓扑上从未创建 Run，重建反复得到 `state_conflict`，按退避重试后最终 `failed` / `needs_operator` |
| 09:36 | 该 Assignment 的第三题无法就绪；其他两队第三题已在前一分钟内就绪 |

## 症状

- 选手看到环境一直 `preparing`，没有失败原因。
- 管理端运行视图显示 `awaiting_cleanup` / `needs_recovery`，看起来像“拓扑有未结动作或内容冲突”。
- 同一拓扑上其实没有任何 Run；重建所针对的拓扑从未被执行过。

## 根因

1. **分类缺陷（直接故障）**：Sysbox 的 409 至少有两种含义——“现在放不下”和“同一个 key 绑定了不同请求”。适配层没有读取响应体，一律当成后者。前者应重试，后者才应阻塞。
2. **容量装箱（触发条件）**：lab 是 2 台 × 5 vCPU；三队同时进入 3 vCPU 的第三题需要三份 3 vCPU。一台 worker 已有一份时只剩 2 vCPU，永远放不下第二份；两台合计 10 vCPU 仍然只能同时容纳两份。
3. **恢复缺口（放大故障）**：容量拒绝被当成永久失败后，重建针对一个从未存在的 Run；销毁无法确认，重试耗尽预算，最终需要人工介入。

放置层只按环境数选择 worker，vCPU/内存准入由 worker 的 Sysbox 决定。这是既有边界，不是本次要改变的行为；但它意味着运维必须按“单台最坏情况装箱”配置容量，而不是按聚合总量。

## 证据

- 适配层日志：`sysbox apply conflict ... body="{\"error\":\"capacity admission rejected: worker-b:capacity_cpu_insufficient\"}"`。
- 运行日志：apply `handed_off` / `apply_payload_conflict`，随后 6 条 rebuild 记录，最终 `state_conflict` / `needs_operator`。
- 放置记录：失败拓扑在 worker-b；worker-b 当时已有一份 3 vCPU 的第三题环境。

## 修复

- 适配层解析 409 响应体：以 `capacity admission rejected:` 开头的拒绝返回可重试的 `ErrApplyAdmissionRefused`；其余 409 仍按 payload 冲突处理。
- reconcile 对可重试拒绝保持 apply `pending`，记录 `worker_admission_refused`，诊断归入 `waiting_for_worker`，同一 worker、同一 key、同一 payload 按退避重试，直到资源释放或就绪截止时间。重建预算不再被误消耗。
- 管理端“等待 worker”的提示补充“或已选 worker 拒绝接纳（资源已满）”。
- 部署 lab 调整为 2 × 6 vCPU：一台可放两份 3 vCPU 环境，三份按 2 + 1 装箱。

## 回归

- Go：`TestSubmitApplyDistinguishesAdmissionRefusalFromPayloadConflict`、`TestApplyAdmissionRefusalRetriesTheSameRequest`、诊断分类单测。
- `make e2e-worker-admission`：从 `E2E_WORKER_LAB` 派生故意缩小到 2 × 5 vCPU 的 lab，三队推进到第三题；断言被拒绝的 apply 保持 `pending`、错误码 `worker_admission_refused`、诊断 `waiting_for_worker`、没有 `rebuild`、generation 仍为 0，而放得下的两套环境保持 ready。
- 部署级验收：2 × 6 vCPU 下三队三题全部进入 ready，第三题在 generation 0 完成，没有 rebuild。同一运行中再次出现 `worker-a:capacity_cpu_insufficient`（约 35 秒内 6 次），apply 保持 pending 并重试，随后成功。

## 残余风险

- 放置层仍不感知 vCPU；如果运维按聚合总量估算，容量等待仍可能发生。现在它表现为可诊断、可重试的 `waiting_for_worker`，而不是烧掉重建预算。
- 归档一个仍在等待准入的 apply 时，`archiveDurable` 会继续推进该 apply；如果它永远无法被接纳，归档清理会等待到提供方截止时间。目前没有“证明目录不存在后放弃未受理 apply”的路径。
- 就绪截止时间到达后，等待会以 timeout 失败；管理员仍需在扩容或腾挪后重置。
