# 一次性试跑比赛（Trial Competition）实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让管理员在「场景」tab 一键试跑某个场景（建 1 队 1 题的 trial 比赛走完整 prepare），在「比赛」tab 看到 verification 结果，复用竞赛健康的沙箱生命周期。

**Architecture:** `Competition` 加 `Kind` 字段（`competition`/`trial`，纯标记不改状态机）。前端抽一个共享的 `buildAndPrepare` 编排函数，`initialize`（2 队 2 题）与 `runTrial`（1 队 1 题）复用。试跑按钮在「场景」tab，通过 AdminConsole 层的 state 跨 tab 触发。

**Tech Stack:** Go（cobra/net/http/testify）、pgx + river（迁移）、React + TypeScript（vitest）

---

## 前置调研结论（实现时直接依赖）

| 事实 | 位置 |
|---|---|
| `NewCompetition(id, name, now)` 只有 `service.Create` 一个生产调用点 | `service.go:52` |
| `competitionLifecycle.Create(ctx, id, name)` 接口签名在 server.go | `server.go:70,126` |
| store 有 4 处 SELECT competitions + 1 处 INSERT 需要加 kind | 见 Task 3 |
| 迁移是版本化 + checksum 校验，`001_init.sql` 的 sha256 写死在 `store.go:142`，**不能改 001** | `store.go:131-172` |
| 前端 `initialize` 硬编码 2 队 2 题 | `AdminConsole.tsx` |
| 前端 `createCompetition(session, id, name)` 无 kind | `admin.ts:42` |

## 文件结构

| 文件 | 职责 |
|---|---|
| `internal/domain/competition/competition.go` | `CompetitionKind` 类型 + `Competition.Kind` |
| `internal/domain/competition/service.go` | `Create` 加 kind 参数 |
| `internal/transport/httpapi/competition_lifecycle.go` | 请求解析 + 校验 kind |
| `internal/transport/httpapi/server.go` | `Create` 接口签名 |
| `internal/infra/postgres/competition.go`、`competition_pilot.go` | kind 列读写 |
| `internal/infra/postgres/migrations/002_add_competition_kind.sql` | 新增迁移 |
| `internal/infra/postgres/migrations/embed.go` | embed 新变量 |
| `internal/infra/postgres/store.go` | migrations 列表加 version 2 |
| `apps/web/src/api/admin.ts` | `Competition.kind` + `createCompetition` 加 kind |
| `apps/web/src/app/AdminConsole.tsx` | 试跑按钮 + `runTrial` + badge + 跨 tab 协调 |
| `docs/schemas/openapi.yaml` | schema 补 kind |

---

### Task 1: CompetitionKind 类型 + Kind 字段

**Files:**
- Modify: `internal/domain/competition/competition.go`

- [ ] **Step 1: 写失败测试**

`internal/domain/competition/competition_test.go` 追加（若文件不存在则新建同包测试）：

```go
func TestNewCompetitionDefaultsToCompetitionKind(t *testing.T) {
	c, err := NewCompetition("c1", "C1", time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, CompetitionKindCompetition, c.Kind)
}

func TestCompetitionValidateRejectsUnknownKind(t *testing.T) {
	c, err := NewCompetition("c1", "C1", time.Now().UTC())
	require.NoError(t, err)
	c.Kind = CompetitionKind("bogus")
	require.ErrorIs(t, c.Validate(), ErrInvalidCompetition)
}
```

若该文件已 import `time` 与 `require`，直接追加；否则在 import 块补 `"time"` 与 `"github.com/stretchr/testify/require"`。

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/domain/competition/ -run 'TestNewCompetitionDefaultsToCompetitionKind|TestCompetitionValidateRejectsUnknownKind' -count=1`
Expected: FAIL，`CompetitionKindCompetition` / `CompetitionKind` / `c.Kind` undefined

- [ ] **Step 3: 实现类型 + 字段**

在 `competition.go` 的 `CompetitionState` 定义之后加：

```go
type CompetitionKind string

const (
	CompetitionKindCompetition CompetitionKind = "competition"
	CompetitionKindTrial       CompetitionKind = "trial"
)
```

`Competition` 结构体在 `Name` 之后加：

```go
	Kind        CompetitionKind  `json:"kind"`
```

`NewCompetition` 返回语句加 `Kind: CompetitionKindCompetition`：

```go
	return Competition{ID: id, Name: name, Kind: CompetitionKindCompetition, State: CompetitionDraft, Version: 1, CreatedAt: now.UTC(), UpdatedAt: now.UTC()}, nil
```

`Validate` 在现有校验后、state switch 前加：

```go
	switch c.Kind {
	case CompetitionKindCompetition, CompetitionKindTrial:
	default:
		return ErrInvalidCompetition
	}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/domain/competition/ -run 'TestNewCompetitionDefaultsToCompetitionKind|TestCompetitionValidateRejectsUnknownKind|TestCompetitionValidate' -count=1`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/domain/competition/competition.go internal/domain/competition/competition_test.go
git commit -m "feat: Competition 加 Kind 字段（competition/trial）"
```

---

### Task 2: service.Create + 接口 + handler 加 kind

**Files:**
- Modify: `internal/domain/competition/service.go`
- Modify: `internal/transport/httpapi/server.go:70,126`
- Modify: `internal/transport/httpapi/competition_lifecycle.go`

- [ ] **Step 1: 改 service.Create**

`service.go` 的 `Create` 改为接收 kind：

```go
func (s *Service) Create(ctx context.Context, id, name string, kind CompetitionKind) (Competition, error) {
	c, err := NewCompetition(id, name, s.now())
	if err != nil {
		return Competition{}, err
	}
	c.Kind = kind
	if err := c.Validate(); err != nil {
		return Competition{}, err
	}
	if err := s.Store.CreateCompetition(ctx, c); err != nil {
		return Competition{}, err
	}
	return c, nil
}
```

- [ ] **Step 2: 改接口签名**

`server.go:70` 与 `server.go:126` 的 `Create(context.Context, string, string) (competition.Competition, error)` 改为：

```go
	Create(context.Context, string, string, competition.CompetitionKind) (competition.Competition, error)
```

- [ ] **Step 3: 改 handler 请求解析 + 校验**

`competition_lifecycle.go` 的 `competitionCreateRequest`（当前 `type competitionCreateRequest struct{ ID, Name string }`）改为：

```go
type competitionCreateRequest struct {
	ID   string                     `json:"id"`
	Name string                     `json:"name"`
	Kind competition.CompetitionKind `json:"kind"`
}
```

`createCompetition` handler 里 `s.competitionLifecycle.Create(r.Context(), body.ID, body.Name)` 之前，加 kind 归一化 + 校验：

```go
	kind := body.Kind
	if kind == "" {
		kind = competition.CompetitionKindCompetition
	}
	if kind != competition.CompetitionKindCompetition && kind != competition.CompetitionKindTrial {
		writeInvalid(w, "invalid competition kind")
		return
	}
```

把 `s.competitionLifecycle.Create(r.Context(), body.ID, body.Name)` 改为：

```go
	c, err := s.competitionLifecycle.Create(r.Context(), body.ID, body.Name, kind)
```

确保 `competition_lifecycle.go` 已 import `"github.com/pku-asal/cyberfield/internal/domain/competition"`。

- [ ] **Step 4: 编译**

Run: `go build ./...`
Expected: 无输出（编译通过）。若有 fake 实现 `Create` 接口，编译会报缺参数，逐个补 `kind competition.CompetitionKind` 参数。

- [ ] **Step 5: 写 handler 测试**

在 `competition_test.go`（或 `competition_lifecycle_test.go`）追加，用现有 `newAdminServer` / `competitionServerComponents` 的 stub：

```go
func TestCreateCompetitionDefaultsKind(t *testing.T) {
	// 用现有 stub，构造一个能记录 Create 收到 kind 的 fake。
	// 若现有 stub 的 Create 只接收 (ctx, id, name)，先给它补上 kind 参数并记录。
	// 请求体不带 kind，断言 stub 收到 CompetitionKindCompetition。
}

func TestCreateCompetitionRejectsInvalidKind(t *testing.T) {
	// POST /v1/admin/competitions，body {"id":"c1","name":"c1","kind":"bogus"}，
	// 断言 400。
}
```

实现这两个测试时先读 `internal/transport/httpapi/competition_test.go` 里 `competitionServerComponents` 返回的 stub 与现有 create 测试写法，照抄其构造方式，把 stub 的 `Create` 补成记录 kind 的版本。

- [ ] **Step 6: 跑测试**

Run: `go test ./internal/transport/httpapi/ ./internal/domain/competition/ -count=1`
Expected: PASS

- [ ] **Step 7: 提交**

```bash
git add internal/domain/competition/service.go internal/transport/httpapi/server.go internal/transport/httpapi/competition_lifecycle.go internal/transport/httpapi/competition_test.go
git commit -m "feat: createCompetition 支持 kind 参数"
```

---

### Task 3: store SQL 加 kind + 迁移 002

**Files:**
- Modify: `internal/infra/postgres/competition.go`
- Modify: `internal/infra/postgres/competition_pilot.go`
- Create: `internal/infra/postgres/migrations/002_add_competition_kind.sql`
- Modify: `internal/infra/postgres/migrations/embed.go`
- Modify: `internal/infra/postgres/store.go`

- [ ] **Step 1: 写迁移 SQL**

新建 `002_add_competition_kind.sql`：

```sql
ALTER TABLE competitions ADD COLUMN kind text NOT NULL DEFAULT 'competition';
```

- [ ] **Step 2: 算 checksum**

Run: `sha256sum internal/infra/postgres/migrations/002_add_competition_kind.sql`
Expected: 输出 64 位 hex，记录该值（后续填入 store.go）。

- [ ] **Step 3: embed 新变量**

`embed.go` 改为：

```go
package migrations

import _ "embed"

//go:embed 001_init.sql
var Initial string

// AddCompetitionKind adds the competition kind column (competition|trial).
//
//go:embed 002_add_competition_kind.sql
var AddCompetitionKind string
```

（删除原「single-baseline / no incremental migration history」注释，因为现在有增量迁移了。）

- [ ] **Step 4: store.go 加 version 2**

`store.go` 的 migrations 列表（当前只有 `{1, migrations.Initial, "2eba4de6..."}`）追加：

```go
		{2, migrations.AddCompetitionKind, "<Step 2 算出的 checksum>"},
```

把 `<Step 2 算出的 checksum>` 替换为实际值。

- [ ] **Step 5: store SQL 加 kind 列**

`competition_pilot.go` 的 `CreateCompetition` INSERT 改为：

```go
	_, err := s.pool.Exec(ctx, `INSERT INTO competitions(id,name,kind,state,version,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, c.ID, c.Name, c.Kind, c.State, c.Version, c.CreatedAt, c.UpdatedAt)
```

**必须加 kind 列的全部 6 处 SELECT**（缺任一处，DB 加载的 `Competition.Kind==""` 会在后续 `Validate()` 处失败）：

| 文件:行 | 函数 | SELECT 形态 |
|---|---|---|
| `competition_pilot.go:26` | `GetCompetition` | 普通 SELECT |
| `competition_pilot.go:35` | `ListCompetitions` | 普通 SELECT |
| `competition.go:238` | `GetCompetitionForAssignment` | JOIN（`return c, c.Validate()`） |
| `competition.go:106` | `EndCompetitionWithAccessRevokes` | FOR UPDATE |
| `competition_archive.go:27` | archive 流程的 GetCompetition | FOR UPDATE |
| `competition_abort_queries.go:23` | abort 流程的 GetCompetition | FOR UPDATE |

每处都是把 `SELECT id,name,state,...` 改成 `SELECT id,name,kind,state,...`，并在 `Scan` 里对应位置加 `&c.Kind`（与列顺序一致）。

`UpdateCompetition` 的 UPDATE 语句**不改**（kind 创建时定、之后不可变，Update 只更新 state/version/时间戳）。

- [ ] **Step 6: 编译 + 迁移测试**

Run: `go build ./...`
Expected: 无输出。

Run: `go test ./internal/infra/postgres/ -run TestUpdateTeamTokenHash -count=1`（验证迁移不破坏现有 store 测试；无 `CYBERFIELD_TEST_DATABASE_URL` 时自动 skip 仍 PASS）
Expected: PASS 或 SKIP

- [ ] **Step 7: 提交**

```bash
git add internal/infra/postgres/competition.go internal/infra/postgres/competition_pilot.go internal/infra/postgres/migrations/ internal/infra/postgres/store.go
git commit -m "feat: competitions 表加 kind 列（迁移 002）"
```

---

### Task 4: 前端 API 层加 kind

**Files:**
- Modify: `apps/web/src/api/admin.ts`
- Test: `apps/web/tests/admin.test.ts`

- [ ] **Step 1: 写失败测试**

`admin.test.ts` 追加（照既有 `vi.stubGlobal("fetch", ...)` 写法）：

```ts
it("creates a competition with kind", async () => {
  const calls: Request[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    calls.push(new Request(input, init));
    return new Response(JSON.stringify({ id: "c1", name: "c1", state: "draft", version: 1, kind: "trial" }), { status: 201 });
  }));
  const competition = await createCompetition(session, "c1", "c1", "trial");
  expect(competition.kind).toBe("trial");
  expect(await calls[0].text()).toBe(JSON.stringify({ id: "c1", name: "c1", kind: "trial" }));
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd apps/web && pnpm test -- admin`
Expected: FAIL，`createCompetition` 不接受第三个参数 / `competition.kind` undefined

- [ ] **Step 3: 改类型 + 函数**

`admin.ts` 的 `Competition` 类型加 `kind?: string`：

```ts
export type Competition = { id: string; name: string; state: CompetitionState; version: number; kind?: string; updated_at?: string };
```

`createCompetition` 加可选 kind 参数：

```ts
export function createCompetition(session: ConsoleSession, id: string, name: string, kind?: string) {
  return post(session)<Competition>("/v1/admin/competitions", { id, name, kind });
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd apps/web && npx tsc -b && pnpm test`
Expected: tsc 无输出，测试 PASS

- [ ] **Step 5: 提交**

```bash
git add apps/web/src/api/admin.ts apps/web/tests/admin.test.ts
git commit -m "feat: 前端 createCompetition 支持 kind"
```

---

### Task 5: 前端试跑按钮 + runTrial + badge

**Files:**
- Modify: `apps/web/src/app/AdminConsole.tsx`

- [ ] **Step 1: 抽共享编排函数**

把 `initialize` 里的「建队题 + freeze + preflight + prepare」抽成 `buildAndPrepare`（放在 `CompetitionsTab` 内、`initialize` 之前）。它接收 `revisionID` 参数（不再闭包用 `revisionID` state）：

```ts
  const buildAndPrepare = async (
    id: string,
    kind: "competition" | "trial",
    teams: { id: string; name: string }[],
    challenges: { id: string; name: string }[],
    revisionID: string,
  ) => {
    await createCompetition(session, id, id, kind);
    const createdTeams = [];
    for (const team of teams) createdTeams.push(await createTeam(session, team.id, team.name));
    const createdChallenges = [];
    for (const challenge of challenges) createdChallenges.push(await createChallenge(session, challenge.id, challenge.name, revisionID));
    let c = await getCompetition(session, id);
    for (const team of createdTeams) await addTeamToCompetition(session, id, team.id, c.version);
    for (const challenge of createdChallenges) await addChallengeToCompetition(session, id, challenge.id, c.version);
    setMessage("冻结比赛…");
    c = await freezeCompetition(session, id, c.version);
    setMessage("preflight 校验…");
    let report = await runPreflight(session, id, c.version);
    for (let i = 0; i < 40 && !report.checks.every((check) => check.state === "passed"); i++) {
      await new Promise((resolve) => setTimeout(resolve, 500));
      report = await runPreflight(session, id, c.version);
    }
    const failed = report.checks.filter((check) => check.state !== "passed");
    if (failed.length > 0) throw new Error("preflight 未通过：" + failed.map((check) => check.name).join("、"));
    setMessage("开始准备沙箱…");
    const prep = await beginPreparation(session, id, c.version, report.id);
    setPreparation(await getPreparation(session, id, prep.id));
    setCompetition(await getCompetition(session, id));
  };
```

把 `initialize` 改为调用它：

```ts
  const initialize = () => run(async () => {
    const id = newID.trim();
    setMessage("创建比赛…");
    await buildAndPrepare(id, "competition",
      [{ id: `${id}-team-a`, name: `${id}-team-a` }, { id: `${id}-team-b`, name: `${id}-team-b` }],
      [{ id: `${id}-small`, name: `${id}-small` }, { id: `${id}-mixed`, name: `${id}-mixed` }],
      revisionID.trim());
    setNewID("");
  }, "已初始化并开始准备");
```

加 `runTrial`：

```ts
  const runTrial = (scenarioID: string, revisionID: string) => run(async () => {
    const id = `trial-${scenarioID}-${Date.now()}`;
    setMessage("创建试跑比赛…");
    await buildAndPrepare(id, "trial",
      [{ id: `${id}-team`, name: `${id}-team` }],
      [{ id: `${id}-challenge`, name: `${id}-challenge` }],
      revisionID);
  }, "试跑已开始准备");
```

- [ ] **Step 2: 跨 tab 协调**

`AdminConsole` 加 `trialScenario` state 与 `trialRevision` state：

```tsx
  const [trialScenario, setTrialScenario] = useState<string>();
  const [trialRevision, setTrialRevision] = useState<string>();
```

`ScenariosTab` 加 `onTrial` prop，每行加「试跑」按钮：

```tsx
  <TableRow ...>
    ...
    <TableCell>
      <Button variant="outline" size="sm" onClick={(e) => { e.stopPropagation(); onTrial(s.scenario_id, s.id); }}>试跑</Button>
    </TableCell>
  </TableRow>
```

`AdminConsole` 把 `onTrial` 传给 `ScenariosTab`：

```tsx
  <ScenariosTab session={session} revisionID={revisionID} onPublished={setRevisionID} onTrial={(scenarioID, revisionID) => { setTrialScenario(scenarioID); setTrialRevision(revisionID); setView("competitions"); }} />
```

`CompetitionsTab` 加 `trialScenario` / `trialRevision` / `onTrialConsumed` prop，内部 useEffect：

```tsx
  useEffect(() => {
    if (!trialScenario || !trialRevision) return;
    onTrialConsumed();
    void runTrial(trialScenario, trialRevision);
  }, [trialScenario, trialRevision]);
```

`AdminConsole` 传 prop 并清空：

```tsx
  <CompetitionsTab session={session} revisionID={revisionID} trialScenario={trialScenario} trialRevision={trialRevision} onTrialConsumed={() => { setTrialScenario(undefined); setTrialRevision(undefined); }} />
```

- [ ] **Step 3: 列表加试跑 badge**

`CompetitionsTab` 的列表行（`<Badge variant={stateVariant(c.state)}>{c.state}</Badge>` 之前或之后）加：

```tsx
  {c.kind === "trial" && <Badge variant="secondary">试跑</Badge>}
```

- [ ] **Step 4: typecheck + 测试**

Run: `cd apps/web && npx tsc -b && pnpm test`
Expected: tsc 无输出，测试 PASS

- [ ] **Step 5: 提交**

```bash
git add apps/web/src/app/AdminConsole.tsx
git commit -m "feat: 管理台场景试跑入口 + 试跑比赛 badge"
```

---

### Task 6: OpenAPI + 端到端验证

**Files:**
- Modify: `docs/schemas/openapi.yaml`

- [ ] **Step 1: OpenAPI 补 kind**

`CreateCompetitionRequest` schema 加 `kind` 字段（先 `grep -n "CreateCompetitionRequest" docs/schemas/openapi.yaml` 找到定义，在 properties 加）：

```yaml
        kind: {type: string, enum: [competition, trial]}
```

`Competition` schema（响应，含 state/version 等）加：

```yaml
        kind: {type: string, enum: [competition, trial]}
```

- [ ] **Step 2: 校验**

Run: `go run ./tools/validate-openapi docs/schemas/openapi.yaml`
Expected: 校验通过

- [ ] **Step 3: 端到端（需后端）**

Run: `make up`
Expected: `all services are healthy`

Run: `go test ./... -count=1`
Expected: 全绿

前端手动冒烟：管理台「场景」tab → 点「试跑」→ 切到「比赛」tab → 出现 trial 比赛（badge「试跑」）→ 准备进度走到 ready → 点 destroy。

- [ ] **Step 4: 提交**

```bash
git add docs/schemas/openapi.yaml
git commit -m "docs: OpenAPI 补 competition kind"
```

---

## 自查结果

**Spec 覆盖：** spec 的「Kind 类型」「createCompetition 加 kind」「DB 迁移 002」「前端试跑按钮 + runTrial + badge」「OpenAPI 补 kind」分别在 Task 1/2/3/5/6 覆盖。spec 的「kind 纯标记不改状态机」体现在：Task 3 明确 `UpdateCompetition` 的 UPDATE 不碰 kind（创建时定、不可变），Task 5 前端试跑不提供 open/archive 入口。

**已明确的设计决策：**
- `NewCompetition` 签名不变（默认 kind=competition），`service.Create` 里显式设 `c.Kind`，避免改动所有测试里的 `NewCompetition(id, name, now)` 调用。
- `buildAndPrepare` 收 `revisionID` 参数而非闭包读 state，因为试跑按钮在 ScenariosTab 传的是「该行 revision」，跟 initialize 用的「点选 revision」可能不同。

**实现期需实读确认的点（非占位符，已给命令）：**
- Task 2 Step 5 与 Task 5 的测试构造，需读现有 `competition_test.go` / `admin.test.ts` 的 stub 写法照抄（计划已指明读哪个文件）。
- Task 3 Step 2 的 checksum 是 `sha256sum` 的派生值，无法预写，已给计算命令。
