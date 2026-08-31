# 一次性试跑比赛（Trial Competition）设计

日期：2026-08-31
状态：已评审通过

## 背景与问题

选题阶段无法验证「赛题能否真正 work」——赛题的服务存活/网络隔离检查（`verification/services.yaml`）只在竞赛准备（prepare 的 verifying 阶段）才执行。此前两条路都走不通：

1. **`make smoke-scenario`** 复用了 `scenario prepare`（沙箱 ID 由 revision 决定性生成 `revision.ID-001`，且 destroyed 行永不物理删除），导致「销毁即烧掉 revision 额度」，只能保留 ready 沙箱占资源；且它验的是「初始化生成值」，不是赛题 service/network 检查。
2. **独立 verify 端点（A′）** 要在没有竞赛上下文的选题阶段复现竞赛准备的验证片段，而 `RuntimeVerifier` 只读、结果无处落库，架构别扭。

## 核心洞察

竞赛路径本身的生命周期是健康的，只是此前没有被试跑复用：

- 竞赛准备的沙箱 ID 是 `cfp-<hash(preparation+item)>-a<attempt>`（**每次 prepare 新 ID**），destroy 走完整清理。
- 赛题 verification 结果天然落在 `PreparationItem`（stage / failure_message）。

所以「试跑」= **一场 `kind=trial` 的竞赛（1 队 1 题），走完整竞赛生命周期**，不新造任何验证机制。

## 架构

```
「场景」tab 点「试跑」
        │
        ▼
建 trial 比赛（1 队 1 题，引用该场景最新 revision）
        │
freeze → preflight → prepare（沙箱 ID = cfp-<hash>-a<attempt>，每次新）
        │
准备项 ready（verification 全过）或 failed（带 failure_message）
        │
管理员在「比赛」tab 看准备进度 = 看 verification 结果
        │
手动 destroy（复用现有 destroy，完整清理）
```

## 后端设计

### Kind 字段

沿用 `CompetitionState` 的风格：

```go
type CompetitionKind string

const (
    CompetitionKindCompetition CompetitionKind = "competition" // 默认
    CompetitionKindTrial       CompetitionKind = "trial"
)
```

`Competition` 加 `Kind` 字段；`createCompetitionRequest` 加 `kind`（可选，缺省 `competition`，向后兼容）；校验非空且 ∈ {competition, trial}，否则 400；列表/详情响应返回 `kind`。

**`kind` 是纯标记，不改变状态机**：试跑比赛与正式比赛走完全相同的状态转换，前端用 `kind` 决定「试跑入口不提供 open/archive、列表打标记」。避免「试跑比赛某些状态非法」的额外校验分支。

### DB 迁移（关键约束）

迁移是版本化 + checksum 校验的（`store.go` 的 migrations 列表写死 `001_init.sql` 的 sha256）。**不能改 `001_init.sql`**，否则存量库 checksum 不匹配会启动失败。必须加增量迁移：

- 新建 `internal/infra/postgres/migrations/002_add_competition_kind.sql`：
  ```sql
  ALTER TABLE competitions ADD COLUMN kind text NOT NULL DEFAULT 'competition';
  ```
- `embed.go` 加 `//go:embed 002_add_competition_kind.sql` 与对应变量，更新「single-baseline」注释
- `store.go` migrations 列表追加 `{2, migrations.AddCompetitionKind, "<sha256>"}`（checksum 在实现时用 `sha256(002 sql)` 计算）

新库先跑 001（无 kind）再跑 002（加 kind）；存量库只跑 002，两者都正确。

## 前端设计

### 试跑入口

「场景」tab 每行加「试跑」按钮，点击后：

1. 生成唯一比赛 ID `trial-<scenario>-<epoch-ms>`（重复试跑不冲突）
2. `createCompetition(id, id, kind="trial")`
3. 建 1 队 `<id>-team` + 1 题 `<id>-challenge`（引用该场景最新 revision）
4. `addTeam` + `addChallenge` → `freeze` → `preflight` 轮询 → `prepare`
5. 切到「比赛」tab 选中该比赛，看准备进度

这是现有 `initialize` 的「1 队 1 题 + kind=trial」变体——抽 `runTrial`，复用 freeze/preflight/prepare 编排逻辑。

### verification 结果展示

复用「比赛详情」的准备进度表，试跑比赛只有 1 行：

- 准备项 `ready` → 赛题 work
- 准备项 `failed` → `failure_message` 显示 service/network 检查失败原因（`RuntimeVerifier` 已产生该信息）

### 比赛列表

`trial` 比赛行加「试跑」badge；不做单独过滤 tab（YAGNI，试跑比赛 destroy 后 state=destroyed 可辨识）。

## 错误处理

| 场景 | 处理 |
|---|---|
| `kind` 非法值 | 400 `invalid competition kind` |
| 缺 `kind` | 默认 `competition` |
| 试跑流程失败 | 复用 `initialize` 的 `run` 包装 → `setError` |
| preflight 未通过 | 复用「轮询 40 次 → 报 failed checks」 |
| 试跑重复 ID | `createCompetition` 已有 idempotency 兜底 |

## 测试

1. **后端单测**：`createCompetition` 缺省 kind=competition / kind=trial / 非法 kind 400；`listCompetitions`/`getCompetition` 返回 kind；store 层 kind 列读写往返。
2. **前端测试**：试跑按钮调用序列（`createCompetition(kind="trial")` + 1 队 1 题引用最新 revision）；比赛列表 trial 行显示 badge。
3. **端到端**（需后端）：试跑一个场景 → 列表出现 trial 标记 → 准备进度走到 ready → destroy。

## 变更文件

| 文件 | 变更 |
|---|---|
| `internal/domain/competition/competition.go` | `CompetitionKind` 类型 + `Competition.Kind` 字段 |
| `internal/transport/httpapi/competition_lifecycle.go` | `createCompetitionRequest` 加 `kind` + 校验 |
| `internal/infra/postgres/competition.go`、`competition_pilot.go` | `kind` 列读写 |
| `internal/infra/postgres/migrations/002_add_competition_kind.sql` | 新增，`ALTER TABLE` |
| `internal/infra/postgres/migrations/embed.go` | 加 embed 变量 |
| `internal/infra/postgres/store.go` | migrations 列表加 version 2 |
| `apps/web/src/api/admin.ts` | `Competition` 加 `kind`，`createCompetition` 加参数 |
| `apps/web/src/app/AdminConsole.tsx` | 场景「试跑」按钮 + `runTrial` + 列表「试跑」badge |
| `docs/schemas/openapi.yaml` | 端点 schema 补 `kind` |
