# CyberField 架构

日期：2026-09-03
状态：已评审通过（本文替代 `docs/architecture/` 下全部历史设计与计划文档）

CyberField 是**靶场编排层**：它决定「哪支队伍在哪道题上拥有哪个环境」，并保证这些环境在比赛时间窗内可用。它不做计分、不做提交判定、不做榜单、不做选手门户——那些交给 CTFd 之类的现成平台，通过本文第四节的 API 对接。

---

## 一、定位与边界

```
┌─ sysbox ─────────────────────────────── 产品 · 通用 ─┐
│ project workspace revision plan run topology          │
│ node network image provisioner data check assert      │
│ agent capability lease                                │
│ 禁止出现：team scenario campaign assignment           │
└───────────────────────────────────────────────────────┘
┌─ cyberfield ─────────────────── 靶场编排层 · 领域特定 ┐
│ scenario team campaign assignment canary access       │
│ 只通过 sysbox 的公开 API 使用它                        │
└───────────────────────────────────────────────────────┘
```

「访问」不在上面的边界之外——它是 CyberField 的核心领域（见 `docs/design/agent-native-and-access.md`）。「谁在什么时候访问哪个环境」依赖 assignment 与 campaign 窗口，是比赛语义，不可外包；真正通用、可拆的只有 WireGuard 数据面，作为 `adapter/wireguard` 内置。

**sysbox 已经是 Nomad 形状的基础设施**，且大部分已落地：agent 注册与 capability 指纹（`pkg/api/agent_registry.go`）、基于 capability 的放置（`scheduler.go: hasCapabilities`）、带租约的 Run（`controlplane.Run` 的 claim/renew/expire）、声明式 HCL 拓扑与 revision CAS。

因此 **CyberField 不实现调度器**。它借用收敛哲学（声明期望、reconcile、每个非终态带 deadline），不借用调度实现——那层归 sysbox。

CyberField 与 Nomad 的三点结构性差异，决定它是 Nomad 之上的 campaign controller 而非一个 job：

1. **allocation 不可互换。** Nomad 的 `count=5` 是五个等价副本；这里每个 assignment 绑定队伍身份，副本身份是一等信息。
2. **有硬时间窗，「全体就绪」是一等状态。** 比赛开始前 N 个环境必须**全部**就绪，差一个即事故；Nomad 的 Deployment 允许部分健康即成功。
3. **失败不能自动替换掉证据。** 队伍环境中可能留有对手攻击痕迹，重建前须先固化证据。

### 参考应用纪律

CyberField 不得使用任何不在 sysbox 公开文档化 API 中的能力：不直连其数据库、不共享 Go 包内部类型、不设特权后门。

作用有二：阻止 sysbox 长出「仅服务 CyberField」的私有接口；使 CyberField 成为 API 缺口的探测器——它一旦需要绕过 API，说明任何第三方都会撞上同一缺口。以架构测试强制。

---

## 二、领域模型

四个实体。旧模型的 `Challenge` 并入 `Scenario`（不计分就不需要独立题目实体），`Preparation` / `PreparationItem` / `Sandbox` 全部消失。

| 实体 | 是什么 | 生命周期 |
|---|---|---|
| `Scenario` | 已发布的不可变赛题 revision（sysbox project + 比赛侧元数据） | 无（不可变） |
| `Team` | 参赛身份单位（教学场景下即一个学生） | 无（标识） |
| `Campaign` | 一次活动：冻结的队伍集 × 赛题集 + 时间窗 | 有，极简 |
| `Assignment` | `(campaign, team, scenario)` → 一个 topology 实例 | **有，系统唯一的原子** |

### D1 · Assignment 没有中间状态字段

```go
type Assignment struct {
    // 期望：commit 时写一次，之后不可变
    ID, CampaignID, TeamID, ScenarioRevisionID string
    TopologyName    string    // 确定性派生，见 D2
    InputsDigest    string    // sensitive 输入的 digest；明文不落库
    ReadyDeadlineAt time.Time

    // 终态：收敛器写一次，之后不可变
    Outcome        *Outcome   // nil = 尚未终态
    FailureClass   string
    FailureMessage string
    Generation     int
}
```

`phase`（provisioning / initializing / verifying / ready）**在表里不存在**，是每次查询时从 sysbox `status.conditions[]` 实时投影出来的。这是「一个事实一个所有者」的直接落地：三层影子状态在结构上无处可长。

### D2 · topology 名确定性派生，不存映射表

```
cf-<campaign_id>-<team_id>-<scenario_short>-g<generation>
```

名字即映射，因此孤儿资源结构上可发现：列出 sysbox 中所有 `cf-` 前缀 topology，凡不在期望表里的即孤儿——一条 SQL 加一次 API 调用即可查出，不需要额外的操作追踪表。

`generation` 处理重置/重建：不复用名字，所以上一代实例未销毁干净不会污染新一代，也让取证时旧实例可保留。

`assignment_subnets` 只记录 `(assignment, generation)` 对 Docker 地址空间的独占
槽位，不是 topology 名映射：名称仍完全由上式派生。在线赛题从
`10.204.0.0/14` 切出 1024 个 `/24`；Docker 拒绝重叠 CIDR，而 reset 会保留旧代
取证，因此槽位必须持久且在 archive 拆净全部代次前不得复用。
reset 同时以 `CYBERFIELD_RESET_READY_TTL` 重置 readiness 窗口，且最多到
`campaign.window_close_at`；不能让旧代的已过 deadline 立即判死新代。

### D3 · Campaign 状态机五个态，没有 `preparing` / `ready`

```
draft ──commit──> committed ──open──> open ──close──> closed ──archive──> archived
   └───────────────────── discard ─────────────────────┘
```

| 态 | 含义 |
|---|---|
| `draft` | 可编辑 |
| `committed` | 期望表单事务落库并冻结，收敛器开始工作 |
| `open` | 访问窗口开启，发访问凭据 |
| `closed` | 访问窗口关闭，**实例保留**（取证窗口） |
| `archived` | 实例已销毁，只留事件账与元数据 |

**「是否全部就绪」不是 campaign 上的字段**，是对 assignments 的投影查询。组织者看到的「28/30 就绪，2 个失败」是查询结果，不是被谁写进去的状态。

### D4 · 队伍与赛题在 commit 时冻结为快照

`campaign_teams` / `campaign_scenarios` 存的是快照，不是外键到可变表。commit 后改队名不影响已冻结的比赛。

---

## 三、收敛器与事件账

### 收敛 = 一个纯函数 + 一个幂等执行器

```go
// 无 IO。这是新仓库最重要的可测点。
func Decide(in DecisionInput) Action
```

`DecisionInput` 聚合 assignment、观测状态、campaign 状态、重建预算与当前时间——
用结构体而非位置参数，是因为动作表需要 campaign 状态（archive 触发销毁）与
重建预算，且这两项将来还会增加，位置参数会不断改签名。

动作表（穷举，测试逐行覆盖）：

| 观测到的实际 | 附加条件 | 动作 |
|---|---|---|
| topology 不存在 | `now < deadline` | 创建并 apply |
| `phase=converging` | `now < deadline` | 等待 |
| `Ready=True` | — | 落终态 `ready` |
| `Asserted=False` | — | 落终态 `failed`，class=`assertion_failed`，message = **赛题作者写的 `error_message`** |
| `phase=failed` | 可重试类 且 `generation < 预算` | 销毁 → `generation+1` 重建 |
| `phase=failed` | 不可重试 或 超预算 | 落终态 `failed` |
| 任意 | `now > deadline` | 落终态 `failed`，class=`timeout`，**附最后一次 conditions 快照** |
| assignment 已终态 | campaign 已 archive | 入销毁队列 |
| 存在 `cf-` 前缀 topology 但无对应 assignment | — | 报告为孤儿（**不自动删**——可能是人工调试） |

三条性质：

- **决策幂等** → 不需要 leader 选举。两个实例同时扫，最坏是重复只读查询。
- **执行幂等** → 创建靠确定性名字（D2），落终态靠版本 CAS。
- **终态写入一律 `context.WithoutCancel`** → 进程退出不会留下永不落终态的 assignment。

### Deadline 三层，最内层最先到点

```
赛题 check 声明超时  <  sysbox topology deadline_at  <  assignment ready_deadline_at
      例 10s                  例 12s(+宽限)                    例 30min
```

不变式：**最先到点的一层是最可诊断的那层**。反过来就是历史事故的形态——声明 10s 的检查实际跑了 133.5s，外层客户端预算先到，拿到的错误是「polling limit reached」，不含任何有用信息。此不变式必须有测试。

### 事件账

```sql
assignment_events(
  id, assignment_id, occurred_at,
  actor,       -- reconciler | admin | access
  from_phase, to_phase,
  reason,      -- 枚举 class
  message,     -- 人类可读；失败时可能来自赛题作者的 error_message
  conditions   -- jsonb 快照；失败时必填（DB 约束）
);
```

append-only，永不更新。**失败必须带 conditions 快照**——历史上那次 10 小时卡死，`failure_class` 与 `failure_message` 全为 NULL、worker 日志 0 行，这是整起事故里最贵的一课。

### 队列只保留不可丢的副作用

`destroy_topology` 与 `revoke_access` 两类。**不再用队列推进任何状态。** 「作业被丢弃 → 资源成孤儿」因此在结构上不存在：收敛器从状态重新推导工作，不从队列条目。

---

## 四、对外契约

### 给计分平台的 API

```
GET    /v1/campaigns/{id}/assignments      就绪总览（投影，非存储字段）
GET    /v1/assignments/{id}                phase + conditions + 事件时间线
POST   /v1/verify-flag                     {value} → {valid, team_id, assignment_id}
POST   /v1/assignments/{id}/access         → WireGuard 配置
DELETE /v1/assignments/{id}/access         吊销
POST   /v1/assignments/{id}/reset          重置到基线（generation+1）
GET    /v1/assignments/{id}/observations   观测事件引用
```

`verify-flag` 是**全局端点**而非挂在 assignment 路径下：计分平台只知道「有支队伍提交了一个值」，不知道它对应 CyberField 内部哪个 assignment——而回答「它属于谁」正是这个端点存在的意义。挂在 assignment 路径下等于要求消费者先知道它正要问的答案。契约与实现均已据此落定（`api/cyberfield.v1.yaml`）。

### canary：校验不需要解密

- 每个 `(team, scenario)` 生成唯一值；只存 `HMAC(master_key, value)` 的 digest，**明文不落库**。
- 注入走 sysbox 的 `sensitive` 输入通道，明文仅存在于 apply 请求体与 run 期间。
- 校验时对提交值算 HMAC 比对 digest —— 数据库泄漏也拿不到 flag。

`verify-flag` 返回 `team_id` 而不只是 `valid`，**这是防串题作弊的机制**：A 队提交 B 队的 flag，计分平台看到 team_id 不匹配即可判定。此能力源于「靶场层拥有凭证」，外部 CTF 平台自身做不到。

### Scenario registry

```
scenario-bundle/
├── sysbox/          ← 标准 sysbox project，sysbox 只看这个子目录
│   ├── main.hcl     （topology + provisioner + check/assert）
│   └── files/
├── canary.yaml      ← 比赛侧：每队唯一值如何生成、注入到哪里
├── observation.yaml ← 比赛侧
└── metadata.yaml
```

发布 = 上传 → schema 校验 + `sysbox validate` → 算 digest → 不可变落库。

**sysbox 永不认识 "scenario bundle" 这个词**，`sysbox up ./scenario-bundle/sysbox` 直接可用——这保证赛题作者能脱离 CyberField 独立开发与自测赛题。

出题者工作流与 canary 注入的完整设计见 `docs/archive/design/scenario-authoring.md`。要点：**cyberfield 不发明注入接口，canary 注入就是 sysbox 的 `sensitive` 变量通道**——出题者在 HCL 里声明 `variable "flag" { sensitive = true }` 并用 provisioner 把值写进环境，cyberfield 在 apply 时生成唯一值填入 `inputs`，职责窄到「生成、填值、存 digest、判定」四点。

### 访问与观测

- **访问**：CyberField 核心领域。`core/access` 拥有租约与 profile 语义（谁、何时、哪个环境、授予/吊销），`adapter/wireguard` 是数据面（MVP 内置 wireguard-go，接口化可换内核）。详见 `docs/design/agent-native-and-access.md`。
- **观测**：Tetragon 事件 → `(topology, node)` → assignment → `(team, scenario)`。只存有界元数据与外部引用，不存原始事件。

---

## 五、仓库结构

```
cyberfield/
├── api/            契约（人写）
│   ├── sysbox.v1.yaml          我们对 sysbox 要求的契约（钉住版本）
│   ├── cyberfield.v1.yaml      我们对外暴露的
│   └── scenario-bundle.schema.json
├── gen/            生成物（永不手改；CI 校验与 api/ 同步）
│   └── sysboxv1/ cyberfieldv1/
├── cmd/
│   ├── cyberfieldd/            服务（角色 api / reconcile / all）
│   └── cyberfield/             CLI
├── internal/
│   ├── core/       ★ 零 IO
│   │   ├── campaign/   模型 + 不变式 + Decide 纯函数
│   │   ├── scenario/   bundle 语义、digest
│   │   ├── canary/     生成与 HMAC 校验
│   │   └── access/     访问租约与 profile 语义
│   ├── app/        用例编排（有 IO，无协议细节）
│   │   ├── reconcile/  收敛循环
│   │   ├── publish/    赛题发布流程
│   │   └── access/     授予与吊销访问
│   └── adapter/    与外界打交道的一切
│       └── sysbox/ postgres/ wireguard/ tetragon/ httpapi/
├── migrations/     只允许追加
├── web/            运维视图前端（CLI 优先，内核跑通后接入）
├── deploy/
├── tests/          集成、e2e、故障注入、架构约束、契约
└── docs/architecture.md
```

分层判据——每层用一句话说清，各配一个架构测试：

| 层 | 一句话 | 可检验判据 |
|---|---|---|
| `core` | 不知道数据库、HTTP、sysbox 存在 | import 列表只有标准库 |
| `app` | 知道「要做什么」，不知道「怎么发出去」 | 只 import `core` 与 ports 接口 |
| `adapter` | 知道协议细节，不做决策 | 无决定业务结果的分支逻辑 |

**为什么不用 feature-first 垂直切分**：整个设计的正确性押在 `Decide` 是纯函数上；把模型、store、HTTP 塞进同一个包会让这条性质守不住。

**为什么契约独立成 `api/` 而非手写客户端**：旧仓库的 `internal/infra/sysbox` 是 2942 行手写代码，那是「没有契约」的必然结果。契约成文后客户端从契约生成，且 CI 可比对 sysbox 实际响应发现漂移。`third_party/` 不适用——它在 Go 中指 vendored 的他人代码，而这些是我们自己的适配器。

### 进程形态

单二进制，角色 `api` / `reconcile` / `all`，默认单进程，**无 leader 选举**。

一个结构性收益：旧系统的 soft-stop 必须给 31 分钟的 `InitializeWorker` 留余量，怎么设都不对（短了白耗重试，长了停机不可接受）。新系统一轮收敛是秒级——apply 是 sysbox 的事，CyberField 只读状态——所以优雅停机窗口只需覆盖「一轮决策 + 一次落库」。这类问题从根上消失，而不是被修好。

---

## 六、存储

```
scenarios(revision_id PK, digest, bundle_ref, published_at, metadata)
campaigns(id PK, name, state, window_open_at, window_close_at, version)
campaign_teams(campaign_id, team_id, name)              -- commit 时冻结的快照
campaign_scenarios(campaign_id, revision_id, display_name, ordinal)
assignments(id PK, campaign_id, team_id, revision_id,
            topology_name UNIQUE, inputs_digest, ready_deadline_at,
            outcome, failure_class, failure_message, generation, version)
assignment_subnets(assignment_id, generation, subnet_index, allocated_at, released_at)
assignment_events(...)                                  -- append-only
canaries(assignment_id, key, digest)                    -- 无明文
access_leases(assignment_id, peer_id, granted_at, revoked_at)  -- peer_id 是 WireGuard peer 标识
observations(assignment_id, source, external_ref, occurred_at, metadata)
```

`assignments` **没有 phase / stage 列**，由 schema 断言测试强制。

迁移从第一天起只允许追加：文件名 `NNN_*.sql`，已存在文件的 sha256 固化在代码中，改动即测试失败。

---

## 七、CyberField 对 sysbox 的契约需求

两仓库唯一协同面。落成 `api/sysbox.v1.yaml`。

| 需求 | 用途 | 状态 |
|---|---|---|
| `GET /v1/topologies/{name}` 返回 `status.conditions[]` + `phase` + `deadline_at` | 收敛器的「实际」输入 | **阻塞 · 待实现** |
| conditions 三态 `True`/`False`/`Unknown` | 区分「未评估」与「评估失败」 | **阻塞 · 待实现** |
| `check` / `assert` + `sysbox_exec` / `sysbox_reach` | 赛题自检下沉；`Asserted` 条件的来源 | **阻塞 · 待实现** |
| `sensitive` 变量输入通道 | canary 注入不泄漏 | **阻塞 · 待实现** |
| topology 自身持有 `deadline_at`，拒绝无限收敛 | 有界性的根治 | 强需求 · 待实现 |
| `GET /v1/topologies` 前缀过滤 | 孤儿检测 | 已有 |
| `reset` 到不可变基线 | assignment 重置 | 已有 |
| agent capability 放置 | 多主机 | 已有 |

`Ready = Applied ∧ Provisioned ∧ Asserted`，由 sysbox 计算并报告，但 **sysbox 只报告不强制**——门禁是消费者策略。CyberField 门禁于 `Ready`（断言不过不发凭证）；调试者可门禁于 `Applied`。

---

## 八、学费清单：每条对应一个结构性约束

这些是历史事故实测换来的。它们不能靠记忆传承，必须变成测试或结构约束。

| 学费 | 强制形式 |
|---|---|
| guest-exec 时延无界：声明 10s 的检查实际跑 133.5s | deadline 分层不变式测试：`check < topology < assignment` |
| River `JobSnooze` 递减 attempt，`MaxAttempts` 永不可达 | 架构测试：`core/campaign` 不 import 任何队列 |
| `context.Canceled` 既被判可重试又用死 ctx 写终态，两头最差 | 架构测试：终态写入路径必须 `context.WithoutCancel` |
| preflight `provider.evidence` 闸静默 `continue`，表空且日志空 | 测试/lint：「不满足」的早返回分支必须有 log 调用 |
| 改历史迁移文件使存量库启动失败 | 测试：已存在迁移的 sha256 固化在代码中 |
| `make clean` 与 `up` 的 compose profile 不对齐，容器全留而库已删 | clean 脚本从 compose.yaml 读 profile，新增 profile 即测试失败 |
| 2×2 硬编码：领域层改了、preflight 漏改 | 矩阵参数化测试（1×1 / 1×N / N×1 / N×M）；模型中不存在「2」这个常量 |
| assignment hash 压进 254 个 /24，12 个环境已撞 CIDR | `assignment_subnets` 的 `(assignment,generation)` 主键 + 活跃槽位 partial unique；四个在线赛题统一使用 `10.204.0.0/14` 的 1024 槽地址池 |
| 三层影子状态机 | schema 断言：`assignments` 无 phase/stage 列 |
| 10 小时卡死而 `failure_message` 全为 NULL | 落 `failed` 时 conditions 快照非空（DB 约束） |
| 赛题服务单线程 `HTTPServer`，一个半开连接即永久堵死 | 赛题模板用 `ThreadingHTTPServer`；服务检查必须带自限超时 |

---

## 九、明确不做

| 不做 | 理由 |
|---|---|
| 计分、提交判定、榜单、选手门户 | 交给 CTFd 等成熟平台；靶场是差异化所在，榜单不是 |
| 多租户 | 目标是单机构使用 |
| leader 选举、水平扩展 worker | 规模上限约 300 assignment（30 队 × 10 题），决策幂等使多实例无害 |
| 工作流引擎（Temporal 等） | 期望状态小且易重新推导，reconciler 更合适；可观测性诉求由事件账以低两个数量级的成本满足 |
| 断言 DSL | sysbox 的 `condition` 用 HCL 布尔表达式即可 |
| 在 sysbox 中引入任何比赛概念 | 违反定位，且一旦引入不可逆 |
| Windows / GOAD | 独立议题，与本架构无依赖 |
| 前端复杂编排 | 前端一次 commit + 轮询；旧版 12+ 步非事务编排作废 |

---

## 附录：历史事故实测事实

保留自已删除的 `issue-triage-2026-09-03.md` 与 `phase1-reconciler-design.md`，作为第八节各条学费的证据。

### guest-exec 时延无界（2026-09-02）

| 观测 | 数据 |
|---|---|
| 窗口内执行总数 | 66 次，全部 `cancelled`，**零完成** |
| 执行速率 | 2 次/分钟（载荷不是原因：20 并发实测 0.4s、40 并发 1.1s，全通过） |
| 单次实际耗时 | 133.5s（ack 02:12:00.500 → failed 02:14:14.035） |
| 该检查声明超时 | `timeout_seconds: 10` —— 从未生效 |
| 客户端预算 | `250ms × 240 = 60s`，且对声明超时不敏感 |
| 取消传播滞后 | 74s |

两个叠加根因：(1) 赛题服务用单线程 `http.server.HTTPServer` 且 `BaseHTTPRequestHandler` 未设 socket 超时，任何半开连接永久占住唯一处理线程；(2) sysbox 的 `timeout_seconds` 对 docker 驱动不生效——`stdcopy.StdCopy` 在劫持连接上裸读，ctx 无法打断。二者形成自持环：超时遗留的 curl 继续占住服务，下一次检查排到队尾。

### 三层影子状态机

```
preparation_items.stage      影子 #1
   ↓ 只读轮询
sandboxes.state（9 态）       影子 #2
   ↓ HTTP 轮询
sysbox topology + run        真实所有者
```

`sandbox.SandboxState` 的 9 个取值中，6 个是 sysbox 状态的纯重述。`competitionrunner.Runner` 五个方法中三个不执行任何动作，只读状态后返回 `RetryAfterError`——所谓「准备」不是状态机，是轮询器。

### `make clean` 后 preflight 必然失败一轮

`provider.evidence` 闸要求 24h 内**真实成功过**的 guest-exec 与 guest-file 记录。`make clean` 删库后这两张表为空，而 `collectInfrastructureEvidence` 在 `Decision != "ready"` 处静默 `continue` 且不记日志，于是「表一直是空的且日志什么都没有」——最难下手的组合。破局需先跑一次真实 provision。

### sysbox 侧三处遗留结构性问题（另仓库，尚未修复）

1. `pkg/agentexec/agent.go` 的 `guest_execution` 分支中，`ReportGuestExecutionStart` → `StateManager` → `mgr.Load()` 全在 `timeout_seconds` 生效**之前**；且 `pkg/state/manager.go` 的 `Load()` 写死 `context.Background()`，连取消都传不进去。
2. agent 命令 WebSocket 两侧均无 ping/pong，心跳走独立 HTTP——命令通道断了 agent 仍报 `online`，控制面无从察觉。表现为「一切正常但什么都不动」。
3. `sysbox_guest_executions` 无界增长（排查时 4605 行）：过期只清 stdout/stderr，从不删行。最易触发运维事故，修法明确（加保留期清理）。
