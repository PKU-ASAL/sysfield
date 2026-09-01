# Sysbox 为产品、CyberField 为参考应用的架构重构设计

日期：2026-09-01
状态：待评审

## 文档定位

本文是**架构决策与阶段分解**文档，不是单个可执行的实现计划。它确定边界、契约与迁移顺序；六个阶段中每一个都需要各自的 spec → plan → 实现循环。第一个要展开的是阶段 0。

## 背景与问题

### 表象

一场比赛在 `preparing` 状态卡死超过 10 小时，UI 上四个准备项全部停在 `verifying`，无任何错误信息，运维无恢复入口。

### 实测证据（生产库）

```
river_job (kind=prepare_competition_item)
 id | state     | attempt | metadata->snoozes | created_at
 12 | available |    0    |        324        | 2026-08-31 15:25:32
 13 | available |    0    |        324        | 2026-08-31 15:25:32
 14 | running   |    2    |        322        | 2026-08-31 15:25:32
 15 | running   |    2    |        322        | 2026-08-31 15:25:32

preparation_items: 4 项 stage=verifying，failure_class / failure_message 全为 NULL
worker 容器日志总行数: 0
competition_commands: 43 条 competition.preflight.run 幂等键（4 场比赛）
```

记录的错误：`scenario service check failed: edge-local: scenario verifier dependency unavailable: guest execution unavailable: context canceled`

### 根因：三层影子状态机

```
preparation_items.stage          影子 #1
   ↓ GetSandbox() 只读轮询
sandboxes.state (9 态)           影子 #2
   ↓ ObserveOperation() HTTP 轮询
Sysbox topology + run            真实所有者
```

`sandbox.SandboxState` 的 9 个取值中，`pending` / `provisioning` / `destroying` / `destroyed` / `destroy_failed` / `quarantined` 均为 Sysbox topology + run 状态的重述。CyberField 真正拥有的只有 `initializing` 与 `verifying`。

`competitionrunner.Runner` 的五个方法中有三个（`Provision` / `Initialize` / `VerifyCanary`）不执行任何动作，仅读取沙箱状态后返回 `RetryAfterError`。因此「准备」不是状态机，是轮询器。

### 为什么循环没有出口

River v0.43 `internal/jobexecutor/job_executor.go:416`：

```go
params = riverdriver.JobSetStateSnoozed(jobRow.ID, nextAttemptScheduledAt, jobRow.Attempt-1, ...)
```

`JobSnooze` 递减 attempt，因此 `MaxAttempts: 25` 永远不可达。三处叠加：

1. `competitionrunner/runtime_verifier.go:118` 的 `retryAfter()` 把任意验证器依赖错误包成 `RetryAfterError{After: 1s}`，无截止时间。
2. `competition/preparation_workflow.go:281` 的 `retryablePreparationError()` 把 `context.Canceled` 判为可重试，导致不写终态、无 `failure_message`。
3. `cmd/cyberfieldd/main.go:63,214` 把 `signal.NotifyContext` 的 ctx 传给 `river.Client.Start()`。River 文档明确：取消传给 `Start` 的 context 等同硬停机，`client.Stop(shutdown)`（main.go:251）成为死代码。每次 SIGTERM 都在飞的 job 上刻一条 `context canceled`。

### 其他已确认缺陷

| 缺陷 | 位置 |
|---|---|
| 2 队 × 2 题硬编码在领域服务与持久层 | `competition/service.go:246`、`postgres/competition_pilot.go:234` |
| 试跑（1 队 1 题）因上述约束必然失败，且 `ErrInvalidPreparation` 未映射 → HTTP 500 | `httpapi/server.go:304`（writeError switch） |
| 11 类 competition 错误未映射，全部落 500「internal server error」 | 同上 |
| 12 处 `s.Store.(interface{...})` 匿名断言，失败即 500；`Service.End` 的生产路径与测试路径不同 | `competition/service.go` |
| `Service.Destroy` 不落任何状态、非事务 | `competition/service.go:422` |
| 前端 `buildAndPrepare` 12+ 步非事务编排，失败留残留 draft 比赛 | `apps/web/src/app/AdminConsole.tsx:295` |
| `idempotencyKey()` 每次调用生成随机 UUID，幂等机制失效 | `apps/web/src/api/admin.ts:17` |
| `preflightAndPrepare` 以 360×500ms 轮询一个 60 秒周期的服务端 loop，每轮一次 POST 写 | `AdminConsole.tsx:274` |
| `internal/` 20142 行生产代码中仅 1 处 `slog` 调用 | `initialization/initialize.go` |
| `competition-parallel` 队列硬编码 `MaxWorkers: 2` | `main.go:207` |
| `postgres` 层 8 个测试文件门控于 `CYBERFIELD_TEST_DATABASE_URL`，`make test` 覆盖为零 | `tests/`、`infra/postgres` |
| `CommitPreparationReady` 将 canary 查询的任意错误映射为 `ErrConflict`，构成第二种永久卡死 | `postgres/competition_pilot.go:633` |
| guest-exec 传输错误原文被丢弃，塌缩为固定字符串 | `infra/sysbox/guestexec.go:300` |

## 核心洞察

### 一、不需要新的 `Environment` 资源

Sysbox 已拥有 `topology`，并已具备 `apply` / `destroy` / `repair` / `reset` / `revisions` / `plan` / `outputs` / `health`，以及带租约 claim / renew / complete 与 `recover` / `resume` 的 Run 执行引擎。所谓 Environment 等于「topology + 装配完成 + 断言通过」——这是同一资源的三个阶段，不是新资源。新增平行资源等于在 Sysbox 内重演影子问题。

CyberField 需要 N 个同场景实例，在 Sysbox 语汇中即 N 个 topology；它今天已经这样用（topology 名为 `cfp-<hash>-a<attempt>`）。

`sysbox up ./project` 是**客户端组合**：读目录 → 建 topology → apply → 等 conditions。CLI 是消费者，不是新的服务端概念。

### 二、Sysbox 的抽象已为本次重构预留了位置

已存在且可直接复用：

| 能力 | 位置 |
|---|---|
| `data` 块 + `DecodeData(config.DataBlock, *hcl.EvalContext)` 处理器接口 | `pkg/config/schema.go:15`、`pkg/runtime/resource_image.go:146` |
| `expandDataBlock` 已把 data 块展开进图 | `pkg/runtime/workspace.go:70` |
| 真实 `hcl.EvalContext`（locals / module outputs / count） | `pkg/config/eval.go` |
| `provisioner "exec"` / `provisioner "file"` HCL 块 | `pkg/config/schema.go:170` |
| `GuestFamily` = linux / windows / unknown，`ShellKind` = linux / powershell / cmd | `pkg/substrate/types.go` |
| `pkg/value.Diff(before, after) []Change` | `pkg/value/diff.go` |
| Postgres state backend | `pkg/state/backend_postgres.go` |
| `GuestFilePut` 只携带 digest + fetch 引用，不含字节 | `pkg/controlplane/model.go` |
| `secret://env/NAME` 引用在 plan 期解析、不入 state | `pkg/secret/reference.go` |

因此本次改造在 Sysbox 侧是**实现缺口**，不是架构缺口。

### 三、定位

**Sysbox 是产品，CyberField 是参考应用。**

- Sysbox 的受众是「需要声明式异构拓扑」的所有人（安全研究、恶意软件分析、教学、网络软件 CI）。它独占的能力是异构同拓扑（docker + firecracker + libvirt 在同一网段）与 firecracker microVM 的密度。
- CyberField 的受众是「办比赛」，是窄领域，且面对已占据心智份额的 CTF 平台生态。

该定位的直接后果：**任何设计决策以「是否让 Sysbox 成为更好的通用产品」为准，而非「是否让 CyberField 更方便」。**

## 架构

拆为三个组件：

```
┌──────────────────────────────────────────────────────────┐
│ Sysbox                                    产品 · 通用     │
│ 声明拓扑 → 起 → 装配 → 断言 → 报告就绪                    │
│ 词汇：project workspace revision plan run topology       │
│       node network image provisioner data check assert   │
│ 禁止出现：team challenge canary competition scenario      │
└──────────────────────────────────────────────────────────┘
┌──────────────────────────────────────────────────────────┐
│ sysbox-gateway              可选伴生产品（今 ingress-agent）│
│ 为外部用户开通到某 topology 的网络访问（WireGuard）        │
│ 依赖：topology outputs。不认识比赛。                       │
└──────────────────────────────────────────────────────────┘
┌──────────────────────────────────────────────────────────┐
│ CyberField                          参考应用 · 领域特定    │
│ 比赛 队伍 题目 assignment 凭证 提交 计分 观测关联          │
│ 只通过 Sysbox 的公开 API 使用它                            │
└──────────────────────────────────────────────────────────┘
```

## 三条不可协商的原则

适用于全部阶段。任一阶段不满足其中任一条，即视为该阶段未完成。

**原则一 · 一个事实一个所有者。** 「实例已就绪」由唯一组件拥有并写入，其他人只读。不存在第二张可写的 stage 表。

**原则二 · 期望一次落库，收敛靠 reconcile。** 期望状态在单个事务内写完；reconciler 反复对比期望与实际并收敛。队列仅保留不可丢的副作用（销毁、吊销）。「作业被丢弃 → 资源成孤儿」因此在结构上不存在：reconciler 从状态重新推导工作，不从队列条目。

**原则三 · 每个非终态都带 deadline。** 超时即落终态失败，并写明 class 与 message。无截止时间的等待是挂起，不是等待。

## Sysbox 侧设计

### S1 · topology status.conditions[]

```jsonc
GET /v1/topologies/{topology}
{
  "name": "cfp-ae956c282d21bbf82afaab2730e2e40c-a1",
  "status": {
    "observed_revision": "sha256:…",
    "phase": "converging",              // converging | ready | failed | destroying | gone
    "deadline_at": "2026-09-01T02:10:00Z",
    "conditions": [
      {"type": "Applied",     "status": "True",  "observed_at": "…"},
      {"type": "Provisioned", "status": "True",  "observed_at": "…"},
      {"type": "Asserted",    "status": "False", "observed_at": "…",
       "reason": "CheckFailed",
       "message": "edge_cannot_reach_core: edge 不应能连到 core:5432，但连上了",
       "failed_checks": ["edge_cannot_reach_core"]},
      {"type": "Ready",       "status": "False", "reason": "AssertionFailed"}
    ],
    "nodes":   [{"name": "edge-local", "address": "10.200.3.4", "state": "running"}],
    "outputs": { }
  }
}
```

`status` 取 `"True"` / `"False"` / `"Unknown"`（Kubernetes 约定）。`Unknown` 表示尚未评估，与 `False`（已评估且失败）语义不同——这个区分是必须的，否则「还没检查」和「检查失败」在消费者侧无法区分。

**两个关键决策：**

**(a) `deadline_at` 属于 Sysbox，不只属于消费者。** Sysbox 自身拒绝无限收敛，因此每个消费者免费获得有界行为。这是产品层面对本次事故根因的根治。

**(b) Sysbox 只报告，不强制。** `Ready = Applied ∧ Provisioned ∧ Asserted`，是计算出的组合条件，不是闸门。断言失败时 Sysbox 照常交付 topology。门禁是消费者策略：

- CyberField 门禁于 `Ready` → 断言不过不发凭证
- 调试者门禁于 `Applied` → 断言失败不影响工作
- 巡检工具订阅 `Asserted` 的翻转

这样「真实行为 × 硬门禁」由消费者实现，Sysbox 保持报告者角色。

### S2 · check / assert（对齐 Terraform）

沿用 Terraform 1.5 的 `check` 块语义，逐字复用其词汇。

```hcl
check "portal_http" {
  data "sysbox_exec" "health" {
    node = sysbox_node.portal
    argv = ["/usr/bin/curl", "-fsS", "--max-time", "5", "http://127.0.0.1:8080/health"]
  }

  assert {
    condition     = data.sysbox_exec.health.exit_code == 0
    error_message = "portal /health 未就绪：exit=${data.sysbox_exec.health.exit_code}"
  }
}

check "edge_cannot_reach_core" {
  data "sysbox_reach" "edge_core" {
    from = sysbox_node.edge
    to   = sysbox_node.core
    port = 5432
  }

  assert {
    condition     = data.sysbox_reach.edge_core.reachable == false
    error_message = "edge 不应能连到 core:5432，但连上了"
  }
}
```

新增项仅三个：

| 新增 | 说明 |
|---|---|
| `check "NAME" {}` | 唯一的新顶级块，纯容器；内含至多一个 scoped `data` 与一个或多个 `assert` |
| `data "sysbox_exec"` | 在节点内执行 argv，导出 `exit_code` / `stdout` / `stderr` / `truncated` |
| `data "sysbox_reach"` | 从 `from` 节点探测 `to` 节点的 `port`，导出 `reachable` |

`assert` / `condition` / `error_message` / 失败产生警告不阻断 / 在 apply 末尾执行——全部照抄，零偏离。`condition` 是任意 HCL 布尔表达式，`&&`、`||`、`contains()`、`can()` 等由 HCL 免费继承，**不发明断言 DSL**。

**三处必须偏离 Terraform：**

1. **check 结果需可通过 API 读取。** Terraform 的 check 结果仅出现在 CLI 输出与 HCP 中。Sysbox 必须将其落入 `status.conditions[]` 的 `Asserted`，并挂到已有的 `GET /v1/topologies/{topology}/health`（`pkg/api/handler_topo.go:173`）。这是消费者读取的唯一途径，属刚需。
2. **探测位置。** Terraform 的 `data "http"` 从 Terraform 运行处探测；`sysbox_exec` 从节点内部探测。这不是词汇偏离，而是通过 data source（Terraform 自身设计的扩展点）做的能力扩展。负向隔离断言（"A 必须**不能**到达 B"）只能从节点内部验证，是本能力的主要动机。
3. **check 不进 apply 依赖图。** 与 Terraform 一致：check 是叶子，不可被其他资源引用，仅在 apply 之后求值，不参与编排排序。此约束同时是保持引擎轻薄的关键——否则需处理 check ↔ resource 的环。

**引擎代码预算：**

| 改动 | 位置 | 估计 |
|---|---|---|
| `Checks []CheckBlock` 加入 `Root` | `pkg/config/schema.go` | ~20 行 |
| `sysbox_exec` 的 `DecodeData` 与求值 | 照 `DataImageResourceHandler` | ~90 行 |
| `sysbox_reach` 的 `DecodeData` 与求值 | 同上 + 查 `pkg/graph` 取地址 | ~110 行 |
| apply 末尾求值 `condition`，落 `Asserted` | `pkg/runtime` | ~120 行 |
| 挂到已有 `/health` 端点 | `pkg/api/handler_topo.go` | ~40 行 |

合计约 380 行，零新依赖，零新外部概念。`sysbox_exec` 是 guest-exec（已是一等 API）的薄包装；`sysbox_reach` 是 guest-exec + 图查询的组合。

**命名**：与已有资源命名一致（`sysbox_node` / `sysbox_image` / `sysbox_network`），采用 `sysbox_exec` / `sysbox_reach`；`exec` 同时与已有的 `provisioner "exec"` 对齐。

### S3 · sensitive 变量（只写输入）

```hcl
variable "canary" {          // 名称由使用者决定，Sysbox 不知道 canary 是什么
  type      = string
  sensitive = true           // → 不入 state、不入 outputs、不进日志
}
```

```
POST /v1/topologies/{topology}/apply   {"inputs": {"canary": "…"}}
```

明文仅存在于请求体与 run 期间，用完即忘。Sysbox 已有正确模式（`pkg/secret.Reference` 在 plan 期解析、不入 state；`GuestFilePut` 只存 digest 与 fetch 引用），只需新增 `secret://input/<key>` 源。

`sensitive` 沿用 Terraform 词汇。

**硬约束（必须有测试，不得仅以注释表达）**：sensitive 变量的值不得出现在 Postgres state backend、topology outputs、run 日志、审计记录中的任何位置。

### S4 · 装配复用已有 provisioner

`provisioner "exec"` / `provisioner "file"` 已存在，不新造装配契约。Ansible 作为**可选的 provisioner 实现**，以独立镜像发布，不进 Sysbox 主镜像——Sysbox 的安装面因此不增长。这是「Sysbox 是产品」定位的直接推论：更通用的组件必须保持轻薄。

## CyberField 侧设计

### C1 · 包级去向

`internal/` 现有 20142 行生产 Go 代码。

| 包 | 行数 | 去向 |
|---|---:|---|
| `domain/sandbox` | 1339 | 删除——topology + conditions 已覆盖 |
| `domain/initialization` | 1168 | 编排部分删除，生成值部分保留（约 300 行） |
| `infra/ansible` | 630 | 迁出——独立 provisioner 镜像 |
| `domain/scenarioverify` | 313 | 迁出——成为 Sysbox 的 `check` / data source |
| `domain/competitionrunner` | 311 | 删除——其存在理由即轮询 |
| `infra/sysbox` | 1342 | 缩为薄 topology 客户端（约 200 行） |
| `domain/access` | 1616 | 拆出为 sysbox-gateway（阶段 5） |
| `domain/competition` | 1952 | 保留，重写 preparation 部分 |
| `domain/scenario` | 1362 | 保留——发布 / 不可变 / registry 属比赛侧职责 |
| `domain/observation` | 524 | 保留——关联到 assignment 是比赛语义 |

终态约 1.3–1.4 万行的纯比赛服务。

### C2 · 单 reconciler

取代全部逐步骤 River 作业。

```
每轮：
  载入所有非终态 competition
  对每个 assignment：
    期望 = (topology 名, revision digest, sensitive 输入)
    实际 = Sysbox GET /v1/topologies/{name} 的 conditions
    动作 ∈ { 创建并 apply, 等待, 落失败, 请求销毁 }
    若 now > assignment.deadline_at → 落终态失败，写 class 与 message
```

reconciler 的正确性只依赖「期望状态写对了」；收敛循环允许失败任意多次，因为每轮从当前状态重新推导工作。

队列（River）仅保留销毁与访问吊销两类不可丢的副作用。

**接口在阶段 3 前后不变**：reconciler 对比的都是「期望的实例」与「实际的实例」，区别仅在实际状态从本地 `sandboxes` 表读还是从 Sysbox conditions 读。这使阶段 3 成为一次数据源替换，而非第二次重构。

### C3 · assignment_events（append-only）

```
assignment_events(id, assignment_id, occurred_at, actor, from_stage, to_stage, reason, message)
```

每次状态推进与每次失败各写一行，永不更新。这是「为什么卡住」的答案来源，也是本次事故中完全缺失的东西。

它以约两个数量级更低的成本，提供工作流引擎方案（曾评估的方案 C）主要的可观测收益。

### C4 · 一次声明式建赛

```
PUT /v1/admin/competitions/{id}
{
  "kind": "competition",
  "scenario_revision_id": "…",
  "teams":      [{"id": "…", "name": "…"}],
  "challenges": [{"id": "…", "name": "…", "revision_id": "…"}]
}
```

单事务写入比赛、队伍、题目、冻结状态与全部 assignment 的期望状态。preflight 与准备由 reconciler 驱动，浏览器只轮询。

取代前端 `buildAndPrepare` 的 12+ 步编排。幂等键由操作派生（`launch:<revision>:<客户端单次点击的 nonce>`），不再每次调用随机生成。

### C5 · 参考应用纪律

> **CyberField 不得使用任何不在 Sysbox 公开文档化 API 中的能力。** 不直连 Sysbox 数据库，不共享 Go 包内部类型，不设特权后门。

作用有二：阻止 Sysbox 长出「仅服务 CyberField」的私有接口；使 CyberField 成为 API 缺口的探测器——它一旦需要绕过 API 才能完成某事，说明任何第三方都会撞上同一缺口。

以架构测试强制，加入 `tests/architecture/boundaries_test.go`（该文件已有 6 个同类测试）：

```go
func TestCyberFieldUsesOnlyPublicSysboxAPI(t *testing.T)
```

断言 `internal/` 仅允许 import 单一 Sysbox 客户端包。

## 场景 bundle 分层

```
scenario-bundle/
├── sysbox/              ← 标准 Sysbox project，Sysbox 只看这个子目录
│   ├── main.hcl         (topology + provisioner + check)
│   └── files/
├── canary.yaml          ← 比赛侧：per-instance 值如何生成
├── scoring.yaml         ← 比赛侧
├── observation.yaml     ← 比赛侧
└── metadata/
```

**Sysbox 永不认识 `scenario bundle` 这个词**，只认识标准 Sysbox project 目录。`sysbox up ./scenario-bundle/sysbox` 直接可用。CyberField 负责外层的发布、digest 与不可变性。

## 迁移阶段

每阶段结束后系统均可用且优于上一阶段。阶段 0 与 1 完全不触碰 Sysbox；阶段 2 完全不触碰 CyberField——**这两条线可并行**。

### 阶段 0 · 止血（仅 CyberField）

| 改动 | 位置 |
|---|---|
| `writeError` 补齐 11 类 competition 错误映射，并携带错误原因 | `httpapi/server.go:304` |
| 前端接入已有 abort API，为 preparing / failed 提供恢复入口 | `AdminConsole.tsx` |
| workflow 失败分支加 `slog` | `competition/preparation_workflow.go` |
| `RetryAfterError` 增加截止时间，超时落终态 | `competitionrunner/runtime_verifier.go:118` |
| `context.Canceled` 单独处理：它表示本进程正在退出，既不应写终态也不应消耗重试预算，故返回 `JobSnooze` 而非 `return err`（现状是后者，两头最差）。deadline 仍照常计时，因此反复重启不会造成无限等待 | `competition/preparation_workflow.go:281`、`infra/river/competition.go:105` |
| `river.Client.Start()` 改用独立生命周期 ctx；配置 `SoftStopTimeout`；信号触发 `Stop(shutdown)` | `cmd/cyberfieldd/main.go:63,214,251` |
| guest-exec 传输错误保留原文 | `infra/sysbox/guestexec.go:300` |

**验收**：制造一次 guest-exec 持续失败，确认准备项在有界时间内落 `failed` 并带 `failure_message`；确认 UI 可见该信息并可中止；确认 worker 重启不再向在飞 job 写入 `context canceled`。

### 阶段 1 · CyberField 收敛（仅 CyberField）

- 删除 `preparation_items.stage`，assignment 就绪度改为对 `sandboxes` 的投影（视图，非可写表）
- 单 reconciler + 每个非终态带 deadline（C2）
- `assignment_events` 事件表（C3）
- 一次声明式建赛端点（C4）
- 拆除 2 队 × 2 题硬编码（`competition/service.go:246`、`postgres/competition_pilot.go:234`）
- 12 处匿名接口断言收敛为显式接口
- `competition-parallel` 队列并发改为可配置
- `postgres` 层测试纳入 CI（compose 起一个 pg）

**验收**：影子 #1 消失；1 队 1 题的试跑可跑通；杀死 worker 进程后比赛仍能自行收敛至终态；`make test` 覆盖 store 层。

### 阶段 2 · Sysbox 长出契约（仅 Sysbox）

- `status.conditions[]` + `deadline_at`（S1）
- `check` / `assert` / `sysbox_exec` / `sysbox_reach`（S2）
- `sysbox up ./project` 等待 conditions

**验收**：`sysbox up` 对一个故意写坏的 project 报出 `Asserted=False` 与作者自写的 `error_message`；Sysbox 独立可用于「起来 + 装配 + 自检」，不依赖 CyberField。

### 阶段 3 · 删除影子 #2（边界）

- 删除 `sandboxes` 九态状态机与 `provider_operations` 轮询
- `infra/sysbox` 缩为薄 topology 客户端
- reconciler 的「实际状态」改读 topology conditions

**验收**：三层状态机变一层；CyberField 不再持有任何实例生命周期状态。

### 阶段 4 · 装配下沉（边界）

- Sysbox 的 `sensitive` 输入通道 + 泄漏测试（S3）
- Ansible 作为独立 provisioner 镜像（S4）
- CyberField 删除 `infra/ansible` 与 `domain/initialization` 的编排部分

**验收**：`sysbox up` 成为完整的赛题自验工具（拓扑 + 装配 + 断言）；sensitive 值不出现在 state / outputs / 日志的自动化测试通过。

### 阶段 5 · 拆出 gateway（拆分）

- `domain/access` + ingress-agent 独立为 sysbox-gateway，依赖 topology outputs

**验收**：gateway 不 import 任何比赛概念；可独立于 CyberField 部署。

## 已决决策与理由

| 决策 | 理由 |
|---|---|
| 不新增 `Environment` 资源，改为扩展 topology 的 conditions | 新增平行资源等于在 Sysbox 内重演影子问题 |
| Sysbox 只报告 conditions，不强制门禁 | 产品需服务多种消费者；门禁策略属消费者。与 Terraform `check` 产生警告而非错误的选择同源 |
| `check` / `assert` 逐字沿用 Terraform 词汇 | Sysbox HCL 已是 Terraform 形状；复用词汇对采用是纯收益，且 `condition` 复用 HCL 表达式求值，无需发明 DSL |
| 断言内置于 Sysbox，不走 provisioner 镜像 | 断言须可重复执行而不产生副作用（provisioner 是变更性的）；失败类别须与装配失败可区分；连通性断言需拓扑图。仅依赖已有 guest-exec，不引入新依赖 |
| Ansible 作为独立可选镜像，不入 Sysbox 主镜像 | 保持更通用组件的安装面轻薄 |
| `domain/access` 留到阶段 5 再拆 | 不在本次故障链上，提前拆会拉长战线 |
| conditions 契约暂不冻结为 OpenAPI，待阶段 3 跑通后再冻结 | 让第一个真实消费者先把契约磨对，而非先写规范再发现不好用 |
| 阶段 0 与 1 不触碰 Sysbox；阶段 2 不触碰 CyberField | 两条线可并行，且各自独立可交付 |

## 明确不做

| 不做 | 理由 |
|---|---|
| 引入 Temporal 或其他工作流引擎 | 对单机 compose 部署是重依赖；工作流是命令式的，代码变更需为在飞 execution 做版本兼容。本系统期望状态小且易重新推导，reconciler 更合适。其可观测性诉求由 `assignment_events` 以低两个数量级的成本满足 |
| 保留 `job_intents` outbox | River 已有 `InsertTx` 提供事务性入队，而 store 持有 pool。该表在解决 River 已解决的问题，且其「insert 后再 MarkDispatched」的两事务结构本身是缺陷源 |
| 发明断言 DSL | `condition` 用 HCL 布尔表达式即可；更复杂的逻辑写进 `sysbox_exec` 调用的脚本 |
| 在 Sysbox 中引入任何比赛概念 | 违反定位；一旦引入即不可逆 |
| 多主机 / 多租户 / 水平扩展 worker | 目标规模为校内及小型正式赛（10–30 队 × 5–10 题），单机或少数几台 |
| Windows / GOAD 支持 | 独立议题，与本重构无依赖关系。已单独评估（缺口为磁盘总线硬编码 virtio、seed 仅支持 cloud-init、WinRM 未实现、无 UEFI），不纳入本 spec |

## 风险与对策

| 风险 | 对策 |
|---|---|
| 收敛模型丢失逐步可见性（"第 3 步 / 共 7 步"） | `assignment_events` 与 `conditions` 必须在同阶段落地，不得延后。阶段 1 的验收包含「能说清为什么卡住」 |
| 操作反馈由同步变为最终一致，前端模型需改 | 阶段 1 的 C4 端点即按「已受理 + 轮询」设计；前端在同阶段调整 |
| conditions 契约发布后难改 | 暂不冻结 OpenAPI（见已决决策）；阶段 3 跑通后再冻结 |
| sensitive 值泄漏进 Sysbox state | 阶段 4 必须包含针对 state backend / outputs / 日志的自动化泄漏测试，且为该阶段的阻塞性验收项 |
| 两仓库需协同发版 | 阶段 2 设计为对 CyberField 完全无感（纯新增）；阶段 3 才产生耦合，届时 Sysbox 侧已稳定 |
| 阶段 1 的 DB 破坏性变更 | 已获授权接受不向后兼容。需增量迁移文件，不得修改 `001_init.sql`（`store.go` 对其做 checksum 校验，改动会使存量库启动失败） |

## 测试

| 层 | 内容 |
|---|---|
| 架构测试 | 新增 `TestCyberFieldUsesOnlyPublicSysboxAPI`；Sysbox 侧新增「HCL 与 API 中不出现比赛词汇」的断言 |
| Sysbox 单元 | `check` 求值、两个 data source 的 `DecodeData`、conditions 组合逻辑、`deadline_at` 到期行为 |
| Sysbox 泄漏测试 | sensitive 值不出现在 state backend / outputs / 日志（阶段 4 阻塞项） |
| CyberField 单元 | reconciler 的动作选择表（含 deadline 到期分支）；显式 store 接口取代匿名断言后，生产路径与测试路径一致 |
| CyberField 集成 | `postgres` 层测试纳入 CI（阶段 1），覆盖建赛事务、assignment 期望状态写入、事件表追加 |
| 故障注入 | guest-exec 持续失败 → 有界时间内落终态；worker 进程被杀 → 比赛自行收敛；apply 中途重启 → 无孤儿资源 |

## 后续文档

本文确定架构与阶段划分。每个阶段各自展开 design + plan，沿用 `docs/architecture/<topic>-design.md` 与 `<topic>-plan.md` 约定：

1. `phase0-stop-the-bleeding-design.md`（下一份）
2. 阶段 1 至 5 各自的 design + plan

## 变更文件（本文档）

- 新增 `docs/architecture/sysbox-boundary-design.md`
