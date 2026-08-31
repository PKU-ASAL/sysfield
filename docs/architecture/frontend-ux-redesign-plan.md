# CyberField 前端 UX 重新设计 实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把管理台重构成 sidebar 布局（场景/比赛）、A 蓝青深色主题、清晰的赛题生命周期，并加上「废弃」软删除、frozen「继续」、实时准备进度。

**Architecture:** 后端加 `discarded` 状态（软删除）和「按比赛查当前 preparation」端点；前端装 shadcn sidebar、改主题、把 AdminConsole 的 tab 结构重构为 sidebar 布局。废弃/继续/实时进度是独立增量，先在现有结构下实现，最后做布局重构。

**Tech Stack:** Go（cobra/net/http/testify）、React + TypeScript（shadcn/ui + sidebar）、Tailwind v4

---

## 前置调研结论（实现时直接依赖）

| 事实 | 位置 |
|---|---|
| 竞赛状态机 domain 方法用 `transition(state, now, update)` 做 version++ + 状态转换 | `competition.go:161-169` |
| `Validate()` 的 state switch 是显式枚举 10 个状态，加 discarded 要补这里 | `competition.go:74-80` |
| service 状态转换方法模式：GetCompetition → 校验 version → domain 方法 → `UpdateCompetition` | `service.go:340 Open` |
| `UpdateCompetition(ctx, c, expected)` 要求 `c.Version == expected+1` | `competition_pilot.go` |
| 只有 `GetPreparation(ctx, id)`（按 id），没有「按 competition 查最新 preparation」 | `competition_pilot.go:318` |
| 前端 `select()` 清空了 preparation 但没重新加载，导致 preparing 比赛看不到进度 | `AdminConsole.tsx:263` |
| shadcn CLI 可用（4.19.0），components.json `baseColor: neutral`（黑白根源之一） | `components.json` |
| 前端 `AdminConsole.tsx` 已 493 行，含 AdminConsole/ScenariosTab/CompetitionsTab/RoomEntry 四个组件 | — |

## 文件结构

| 文件 | 职责 |
|---|---|
| `internal/domain/competition/competition.go` | 加 `CompetitionDiscarded` + `Discard()` domain 方法 |
| `internal/domain/competition/service.go` | 加 `Discard` 服务方法 |
| `internal/domain/competition/ports.go` | 加 `GetPreparationByCompetition` 接口 |
| `internal/transport/httpapi/competition_lifecycle.go` | 加 discard + 当前 preparation 端点 |
| `internal/transport/httpapi/server.go` | 注册路由 + 接口签名 |
| `internal/infra/postgres/competition_pilot.go` | 加 `GetPreparationByCompetition` |
| `apps/web/src/components/ui/sidebar.tsx` | shadcn sidebar（gh-proxy 下载） |
| `apps/web/src/index.css` | A 蓝青主题 |
| `apps/web/src/api/admin.ts` | 加 `discardCompetition`、`getCurrentPreparation` |
| `apps/web/src/app/AdminConsole.tsx` | 废弃/继续/实时进度 + sidebar 重构 |
| `apps/web/src/app/App.tsx` | sidebar 布局入口 |
| `docs/schemas/openapi.yaml` | discard + preparation 端点 schema |

---

### Task 1: Competition 加 discarded 状态

**Files:**
- Modify: `internal/domain/competition/competition.go`
- Test: `internal/domain/competition/competition_test.go`

- [ ] **Step 1: 写失败测试**

`competition_test.go` 追加（该文件已存在，之前 Task 1 建过）：

```go
func TestCompetitionDiscardFromDraft(t *testing.T) {
	c, err := NewCompetition("c1", "C1", time.Now().UTC())
	require.NoError(t, err)
	require.NoError(t, c.Discard(time.Now().UTC()))
	require.Equal(t, CompetitionDiscarded, c.State)
}

func TestCompetitionDiscardFromFrozen(t *testing.T) {
	c, err := NewCompetition("c1", "C1", time.Now().UTC())
	require.NoError(t, err)
	require.NoError(t, c.Freeze(time.Now().UTC()))
	require.NoError(t, c.Discard(time.Now().UTC()))
	require.Equal(t, CompetitionDiscarded, c.State)
}

func TestCompetitionDiscardRejectsRunning(t *testing.T) {
	c, err := NewCompetition("c1", "C1", time.Now().UTC())
	require.NoError(t, err)
	require.NoError(t, c.Freeze(time.Now().UTC()))
	require.NoError(t, c.BeginPreparation(true, time.Now().UTC()))
	require.ErrorIs(t, c.Discard(time.Now().UTC()), ErrCompetitionTransition)
}
```

（若 `time`/`require` 未 import 则补。）

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/domain/competition/ -run TestCompetitionDiscard -count=1`
Expected: FAIL，`CompetitionDiscarded` / `c.Discard` undefined

- [ ] **Step 3: 加常量 + 方法 + Validate**

`competition.go` 的 state 常量块（`CompetitionDraft` 那一段）末尾加：

```go
	CompetitionDiscarded CompetitionState = "discarded"
```

`Validate()` 的 state switch 加 `CompetitionDiscarded`：

```go
	case CompetitionDraft, CompetitionFrozen, CompetitionPreparing, CompetitionReady, CompetitionRunning, CompetitionEnded, CompetitionArchived, CompetitionFailed, CompetitionAborting, CompetitionAborted, CompetitionDiscarded:
```

在 `CompleteAbort` 之后加：

```go
func (c *Competition) Discard(now time.Time) error {
	if (c.State != CompetitionDraft && c.State != CompetitionFrozen) || now.IsZero() {
		return ErrCompetitionTransition
	}
	return c.transition(CompetitionDiscarded, now, nil)
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/domain/competition/ -run TestCompetitionDiscard -count=1 -v`
Expected: 3 个用例 PASS

- [ ] **Step 5: 提交**

```bash
git add internal/domain/competition/competition.go internal/domain/competition/competition_test.go
git commit -m "feat: Competition 加 discarded 废弃状态"
```

---

### Task 2: discard 端点

**Files:**
- Modify: `internal/domain/competition/service.go`
- Modify: `internal/transport/httpapi/server.go`（接口签名 + 路由）
- Modify: `internal/transport/httpapi/competition_lifecycle.go`
- Test: `internal/transport/httpapi/competition_lifecycle_test.go`

- [ ] **Step 1: 加 service.Discard**

`service.go` 的 `Open` 方法之后加（照 `Open` 的模式）：

```go
func (s *Service) Discard(ctx context.Context, id string, expectedVersion int64) (Competition, error) {
	c, err := s.Store.GetCompetition(ctx, id)
	if err != nil {
		return Competition{}, err
	}
	if c.Version != expectedVersion {
		return Competition{}, ErrVersionConflict
	}
	if err = c.Discard(s.now()); err != nil {
		return Competition{}, err
	}
	if err = s.Store.UpdateCompetition(ctx, c, expectedVersion); err != nil {
		return Competition{}, err
	}
	return c, nil
}
```

- [ ] **Step 2: 接口签名**

`server.go` 里 `CompetitionLifecycle` 接口（约第 70 行附近，跟 `Create`/`Freeze` 并列）加：

```go
	Discard(context.Context, string, int64) (competition.Competition, error)
```

- [ ] **Step 3: handler + 路由**

`competition_lifecycle.go` 加 handler（照 `openCompetition`/`endCompetition` 的写法，用 `competitionVersionRequest` 解 body）：

```go
func (s *server) discardCompetition(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	var body competitionVersionRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	c, err := s.competitionLifecycle.Discard(r.Context(), r.PathValue("competition"), body.ExpectedVersion)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}
```

`server.go` 的 `competitionLifecycle != nil` 路由块里（`archive` 路由旁边）加：

```go
		mux.HandleFunc("POST /v1/admin/competitions/{competition}/discard", s.discardCompetition)
```

- [ ] **Step 4: 编译**

Run: `go build ./...`
Expected: 无输出。若测试 stub 实现 `CompetitionLifecycle` 接口，补 `Discard` 方法。

- [ ] **Step 5: 写测试**

读 `competition_lifecycle_test.go` 的 `lifecycleStub`（实现 CompetitionLifecycle 接口），补 `Discard` 方法（记录调用），追加测试：

```go
func TestDiscardCompetition(t *testing.T) {
	// POST /v1/admin/competitions/{id}/discard，body {"expected_version":N}，
	// 断言 stub 收到 Discard(id, N) 且返回 200。
}
```

实现时照该文件既有 lifecycle 测试（如 endCompetition 的测试）构造。

- [ ] **Step 6: 跑测试**

Run: `go test ./internal/transport/httpapi/ ./internal/domain/competition/ -count=1`
Expected: PASS

- [ ] **Step 7: 提交**

```bash
git add internal/domain/competition/service.go internal/transport/httpapi/server.go internal/transport/httpapi/competition_lifecycle.go internal/transport/httpapi/competition_lifecycle_test.go
git commit -m "feat: 废弃比赛端点（draft/frozen → discarded）"
```

---

### Task 3: 按比赛查当前 preparation

**Files:**
- Modify: `internal/domain/competition/ports.go`
- Modify: `internal/infra/postgres/competition_pilot.go`
- Modify: `internal/transport/httpapi/server.go` + `competition_lifecycle.go`
- Test: `internal/transport/httpapi/competition_lifecycle_test.go`

- [ ] **Step 1: 加 store 方法**

`competition_pilot.go` 加（返回某比赛最新的一条 preparation）：

```go
func (s *Store) GetPreparationByCompetition(ctx context.Context, competitionID string) (competition.Preparation, error) {
	var p competition.Preparation
	err := s.pool.QueryRow(ctx, `SELECT id,competition_id,frozen_version,preflight_id,state,expected_items,version,created_at,updated_at FROM preparations WHERE competition_id=$1 ORDER BY created_at DESC LIMIT 1`, competitionID).
		Scan(&p.ID, &p.CompetitionID, &p.FrozenVersion, &p.PreflightID, &p.State, &p.ExpectedItems, &p.Version, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, sandbox.ErrNotFound
	}
	return p, mapError(err)
}
```

（确认 `competition_pilot.go` 已 import `pgx` 和 `sandbox`，没有则补；`Preparation` 的字段名以 `preparation.go` 实际定义为准。）

- [ ] **Step 2: 接口**

`ports.go` 加（若 `Preparation` 相关接口不在 ports.go，找到定义它的地方加）：

```go
	GetPreparationByCompetition(context.Context, string) (Preparation, error)
```

- [ ] **Step 3: handler + 路由**

`competition_lifecycle.go` 加：

```go
func (s *server) getCompetitionPreparation(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	p, err := s.competitionLifecycle.GetPreparationByCompetition(r.Context(), r.PathValue("competition"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}
```

`server.go` 路由加（在 `GET /v1/admin/competitions/{competition}/preparations/{preparation}` 旁边）：

```go
		mux.HandleFunc("GET /v1/admin/competitions/{competition}/preparation", s.getCompetitionPreparation)
```

接口签名加 `GetPreparationByCompetition(context.Context, string) (competition.Preparation, error)`。

- [ ] **Step 4: 编译 + 测试**

Run: `go build ./...` 然后 `go test ./internal/transport/httpapi/ ./internal/domain/competition/ -count=1`
Expected: 编译通过、测试 PASS（stub 补 `GetPreparationByCompetition`）

- [ ] **Step 5: 提交**

```bash
git add internal/domain/competition/ports.go internal/infra/postgres/competition_pilot.go internal/transport/httpapi/server.go internal/transport/httpapi/competition_lifecycle.go internal/transport/httpapi/competition_lifecycle_test.go
git commit -m "feat: 按比赛查询当前 preparation 端点"
```

---

### Task 4: shadcn 原生 sidebar 组件 + A 蓝青主题

**Files:**
- Create: `apps/web/src/components/ui/sidebar.tsx`（下载 shadcn 原生源码）
- Create: `apps/web/src/components/ui/sheet.tsx`
- Create: `apps/web/src/components/ui/skeleton.tsx`
- Create: `apps/web/src/components/ui/tooltip.tsx`
- Create: `apps/web/src/hooks/use-mobile.ts`
- Modify: `apps/web/src/index.css`

- [ ] **Step 1: 下载 shadcn 原生组件（gh-proxy 代理 GitHub）**

`ui.shadcn.com` 和 GitHub 直连都超时，用 `gh-proxy.org` 代理下载（已实测可达）：

```bash
cd apps/web
BASE="https://gh-proxy.org/https://raw.githubusercontent.com/shadcn-ui/ui/main/apps/v4/registry/new-york-v4"
mkdir -p src/hooks
curl -sL "$BASE/ui/sidebar.tsx"      -o src/components/ui/sidebar.tsx
curl -sL "$BASE/ui/sheet.tsx"        -o src/components/ui/sheet.tsx
curl -sL "$BASE/ui/skeleton.tsx"     -o src/components/ui/skeleton.tsx
curl -sL "$BASE/ui/tooltip.tsx"      -o src/components/ui/tooltip.tsx
curl -sL "$BASE/hooks/use-mobile.ts" -o src/hooks/use-mobile.ts
```

Expected: 5 个文件下载成功（sidebar.tsx 约 726 行，其余各几十行）。

- [ ] **Step 2: 改 sidebar.tsx 的 import 路径**

`sidebar.tsx` 用了 registry 前缀 `@/registry/new-york-v4/`，改成项目路径（sheet/tooltip/skeleton/use-mobile 已经是项目路径 `@/lib/utils` 等，无需改，只有 sidebar.tsx 带前缀）：

```bash
cd apps/web
sed -i 's|@/registry/new-york-v4/hooks/|@/hooks/|g; s|@/registry/new-york-v4/lib/|@/lib/|g; s|@/registry/new-york-v4/ui/|@/components/ui/|g' src/components/ui/sidebar.tsx
```

Expected: `grep "@/registry/" src/components/ui/sidebar.tsx` 无输出。

- [ ] **Step 3: 改主题为 A 蓝青**

`index.css` 的 `.dark` 块（因为 App 强制 dark）改这几个 token：

```css
.dark {
    --background: oklch(0.13 0.02 255);
    --foreground: oklch(0.985 0 0);
    --card: oklch(0.17 0.03 255);
    --card-foreground: oklch(0.985 0 0);
    --primary: oklch(0.55 0.2 262);
    --primary-foreground: oklch(0.985 0 0);
    --secondary: oklch(0.24 0.03 255);
    --accent: oklch(0.7 0.15 195);
    --ring: oklch(0.55 0.2 262);
    --border: oklch(1 0 0 / 12%);
    /* 其余 token（muted/destructive/chart/sidebar）保持原值不动 */
}
```

`components.json` 的 `baseColor` 改成 `blue`（`"baseColor": "neutral"` → `"blue"`），让后续 `shadcn add` 生成组件时用蓝色。

- [ ] **Step 4: typecheck + 测试**

Run: `cd apps/web && npx tsc -b && pnpm test`
Expected: tsc 无输出、测试 PASS（sidebar.tsx 依赖的 radix-ui 原语 Dialog/Tooltip/Slot 都在 unified `radix-ui` 包内，`lucide-react`/`class-variance-authority` 已装）

- [ ] **Step 5: 提交**

```bash
git add apps/web/src/components/ui/sidebar.tsx apps/web/src/components/ui/sheet.tsx apps/web/src/components/ui/skeleton.tsx apps/web/src/components/ui/tooltip.tsx apps/web/src/hooks/use-mobile.ts apps/web/src/index.css apps/web/components.json
git commit -m "feat: shadcn 原生 sidebar 组件 + A 蓝青深色主题"
```

---

### Task 5: 前端废弃按钮 + discard API

**Files:**
- Modify: `apps/web/src/api/admin.ts`
- Modify: `apps/web/src/app/AdminConsole.tsx`
- Test: `apps/web/tests/admin.test.ts`

- [ ] **Step 1: 写失败测试**

`admin.test.ts` 追加（照既有 `vi.stubGlobal("fetch", ...)` 写法）：

```ts
it("discards a competition", async () => {
  const calls: Request[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    calls.push(new Request(input, init));
    return new Response(JSON.stringify({ id: "c1", name: "c1", state: "discarded", version: 2, kind: "competition" }), { status: 200 });
  }));
  const competition = await discardCompetition(session, "c1", 1);
  expect(competition.state).toBe("discarded");
  expect(await calls[0].text()).toBe(JSON.stringify({ expected_version: 1 }));
});
```

- [ ] **Step 2: 跑测试失败**

Run: `cd apps/web && pnpm test -- admin`
Expected: FAIL，`discardCompetition` not exported

- [ ] **Step 3: 加 API 函数**

`admin.ts` 加：

```ts
export function discardCompetition(session: ConsoleSession, competitionID: string, version: number) {
  return post(session)<Competition>(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/discard`, { expected_version: version });
}
```

- [ ] **Step 4: 比赛列表加「废弃」按钮**

`AdminConsole.tsx` 的 `CompetitionsTab` 列表行，`<Badge variant={stateVariant(c.state)}>{c.state}</Badge>` 旁边加：

```tsx
  {(c.state === "draft" || c.state === "frozen") && (
    <Button variant="ghost" size="sm" onClick={(e) => { e.stopPropagation(); void discard(c.id, c.version); }}>废弃</Button>
  )}
```

`CompetitionsTab` 内加 discard 函数：

```tsx
  const discard = (id: string, version: number) => run(async () => {
    await discardCompetition(session, id, version);
    await load();
  }, "已废弃");
```

（`run` 是已有的包装函数。`discardCompetition` 加进 `admin.ts` 的 import。）

- [ ] **Step 5: typecheck + 测试**

Run: `cd apps/web && npx tsc -b && pnpm test`
Expected: tsc 无输出、测试 PASS

- [ ] **Step 6: 提交**

```bash
git add apps/web/src/api/admin.ts apps/web/src/app/AdminConsole.tsx apps/web/tests/admin.test.ts
git commit -m "feat: 比赛列表废弃按钮"
```

---

### Task 6: 继续按钮 + 实时进度修复

**Files:**
- Modify: `apps/web/src/api/admin.ts`
- Modify: `apps/web/src/app/AdminConsole.tsx`
- Test: `apps/web/tests/admin.test.ts`

- [ ] **Step 1: 加 getCurrentPreparation API**

`admin.ts` 加：

```ts
export function getCurrentPreparation(session: ConsoleSession, competitionID: string) {
  return createApiClient(session).get<Preparation>(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/preparation`);
}
```

（`Preparation` 类型已在 admin.ts 定义，若无则补 `export type Preparation = { id: string; competition_id: string; state: string; expected_items: number };`）

- [ ] **Step 2: 修 select 实时加载 preparation**

`AdminConsole.tsx` 的 `select` 改为：

```tsx
  const select = async (id: string) => {
    setSelectedID(id); setMessage(undefined); setError(undefined); setPreparation(undefined);
    try {
      const c = await getCompetition(session, id);
      setCompetition(c);
      if (c.state === "preparing") {
        const prep = await getCurrentPreparation(session, id);
        setPreparation(await getPreparation(session, id, prep.id));
      }
    } catch (reason) { setError(reason instanceof Error ? reason.message : "加载失败"); }
  };
```

这样选中 preparing 比赛会自动加载准备项，现有轮询 effect（`getPreparation` 2 秒一次）就会启动。

- [ ] **Step 3: frozen 比赛加「继续」按钮**

`CompetitionsTab` 加 continue 函数（复用 buildAndPrepare 里的 preflight+prepare 逻辑，抽出共享函数）：

先抽一个 `preflightAndPrepare`（从 `buildAndPrepare` 里抽出 preflight 轮询 + prepare 那段）：

```tsx
  const preflightAndPrepare = async (id: string, c: Competition) => {
    setMessage("preflight 校验…");
    let report = await runPreflight(session, id, c.version);
    for (let i = 0; i < 360 && !report.checks.every((check) => check.state === "passed"); i++) {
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

`buildAndPrepare` 里的 preflight+prepare 那段替换成调用 `preflightAndPrepare(id, c)`（`c` 是 freeze 后拿到的 competition）。

`CompetitionsTab` 加：

```tsx
  const resume = (c: Competition) => run(async () => {
    await preflightAndPrepare(c.id, c);
  }, "已继续准备");
```

比赛详情的生命周期按钮区，`state === "frozen"` 时加：

```tsx
  {state === "frozen" && <Button onClick={() => drive(resume, "已继续准备")} disabled={busy}>继续</Button>}
```

（`drive` 是已有的包装函数。）

- [ ] **Step 4: typecheck + 测试**

Run: `cd apps/web && npx tsc -b && pnpm test`
Expected: tsc 无输出、测试 PASS

- [ ] **Step 5: 提交**

```bash
git add apps/web/src/api/admin.ts apps/web/src/app/AdminConsole.tsx
git commit -m "feat: frozen 继续按钮 + 选中 preparing 自动加载进度"
```

---

### Task 7: sidebar 布局重构

**Files:**
- Modify: `apps/web/src/app/App.tsx`
- Modify: `apps/web/src/app/AdminConsole.tsx`

- [ ] **Step 1: 用 sidebar 骨架重构 AdminConsole**

用 shadcn sidebar 的 `SidebarProvider` + `Sidebar` + `SidebarContent` + `SidebarMenu` 组件，把 AdminConsole 的顶部 tab 换成左侧 sidebar。`AdminConsole` 组件改为：

```tsx
import { SidebarProvider, Sidebar, SidebarContent, SidebarGroup, SidebarGroupLabel, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarHeader } from "@/components/ui/sidebar";

export function AdminConsole({ session, onExit }: { session: ConsoleSession; onExit: () => void }) {
  const [view, setView] = useState<"scenarios" | "competitions">("scenarios");
  const [revisionID, setRevisionID] = useState("");
  const [launch, setLaunch] = useState<LaunchRequest>();
  return (
    <SidebarProvider>
      <Sidebar>
        <SidebarHeader>
          <div className="flex items-center gap-2 px-2 py-3 font-bold">
            <ShieldCheck className="size-5 text-primary" />
            <span>CyberField</span>
          </div>
        </SidebarHeader>
        <SidebarContent>
          <SidebarGroup>
            <SidebarGroupLabel>管理台</SidebarGroupLabel>
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton isActive={view === "scenarios"} onClick={() => setView("scenarios")}>
                  <Boxes /> 场景
                </SidebarMenuButton>
              </SidebarMenuItem>
              <SidebarMenuItem>
                <SidebarMenuButton isActive={view === "competitions"} onClick={() => setView("competitions")}>
                  <Flag /> 比赛
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroup>
        </SidebarContent>
      </Sidebar>
      <SidebarInset>
        <header className="flex h-14 items-center justify-between px-6 border-b">
          <div className="text-sm text-muted-foreground">管理员 · 控制平面</div>
          <Button variant="ghost" size="icon" onClick={onExit}><LogOut /></Button>
        </header>
        <main className="flex-1 overflow-y-auto p-6">
          {view === "scenarios"
            ? <ScenariosTab session={session} revisionID={revisionID} onPublished={setRevisionID} onLaunch={(kind, scenarioID, revisionID) => { setLaunch({ kind, scenarioID, revisionID }); setView("competitions"); }} />
            : <CompetitionsTab session={session} revisionID={revisionID} launch={launch} onLaunchConsumed={() => setLaunch(undefined)} />}
        </main>
      </SidebarInset>
    </SidebarProvider>
  );
}
```

（这是 shadcn `sidebar-07` block 的标准 dashboard 布局：`SidebarProvider` 包 `Sidebar`（导航）+ `SidebarInset`（header + main）。`LaunchRequest` 类型、`ScenariosTab`/`CompetitionsTab` 组件、`launch` 跨 tab 协调逻辑都在当前代码里已有，保持不变。从 lucide 引入 `Boxes`/`Flag`/`ShieldCheck`，从 `@/components/ui/sidebar` 引入 Sidebar 系列。若组件名跟 Task 4 下载的 `sidebar.tsx` 里导出的不符，以该文件实际导出为准。）

- [ ] **Step 2: 移除旧的顶部 tab**

删掉 AdminConsole 里的 `Tabs`/`TabsList`/`TabsTrigger` 那段（约 35-45 行），以及不再用的 `Tabs` import。

- [ ] **Step 3: typecheck + 测试**

Run: `cd apps/web && npx tsc -b && pnpm test`
Expected: tsc 无输出、测试 PASS（`AdminConsole.test.tsx` 若按「试跑」按钮定位，仍能找到；若因布局变化失败，更新测试定位）

- [ ] **Step 4: 提交**

```bash
git add apps/web/src/app/App.tsx apps/web/src/app/AdminConsole.tsx
git commit -m "feat: 管理台 sidebar 布局（场景/比赛）"
```

---

### Task 8: OpenAPI + 端到端

**Files:**
- Modify: `docs/schemas/openapi.yaml`

- [ ] **Step 1: OpenAPI 补两个端点**

照现有 competition 生命周期端点的写法，加：

```yaml
  /v1/admin/competitions/{competition}/discard:
    post:
      operationId: discardCompetition
      security: [{AdminBearer: []}]
      parameters:
        - $ref: "#/components/parameters/CompetitionID"
        - $ref: "#/components/parameters/IdempotencyKey"
      requestBody:
        required: true
        content: {application/json: {schema: {$ref: "#/components/schemas/ExpectedVersionRequest"}}}
      responses:
        "202": {description: Competition discarded}
        "400": {$ref: "#/components/responses/BadRequest"}
        "401": {$ref: "#/components/responses/Unauthorized"}
        "409": {$ref: "#/components/responses/Conflict"}
  /v1/admin/competitions/{competition}/preparation:
    get:
      operationId: getCompetitionPreparation
      security: [{AdminBearer: []}]
      parameters: [{$ref: "#/components/parameters/CompetitionID"}]
      responses:
        "200": {description: Latest preparation for this competition, content: {application/json: {schema: {$ref: "#/components/schemas/Preparation"}}}}
        "401": {$ref: "#/components/responses/Unauthorized"}
        "404": {$ref: "#/components/responses/NotFound"}
```

（先 `grep -n "ExpectedVersionRequest\|Preparation:" docs/schemas/openapi.yaml` 确认 schema 名已有——discard 照抄 open 端点的 `ExpectedVersionRequest` + `IdempotencyKey` + `"202"` 写法，因为 discard handler 走 `versionLifecycle` 幂等路径。）

- [ ] **Step 2: 校验**

Run: `go run ./tools/validate-openapi docs/schemas/openapi.yaml`
Expected: 通过

- [ ] **Step 3: 端到端（需后端）**

Run: `make up` → `all services are healthy`

Run: `go test ./... -count=1` + `cd apps/web && npx tsc -b && pnpm test`
Expected: 全绿

前端手动冒烟：场景 tab 部署 → 等 preparing 进度实时显示 → ready → 选手凭证 → destroy；draft/frozen 比赛点「废弃」从列表消失；frozen 点「继续」走通。

- [ ] **Step 4: 提交**

```bash
git add docs/schemas/openapi.yaml
git commit -m "docs: OpenAPI 补 discard 与 preparation 端点"
```

---

## 自查结果

**Spec 覆盖：** 设计文档的「废弃软删除」「frozen 继续+废弃」「实时进度」「sidebar 布局」「A 蓝青主题」「场景页/比赛页结构」分别在 Task 1-2（废弃）、Task 6（继续+实时进度）、Task 7（sidebar）、Task 4（主题）、Task 5-7（页面）覆盖。

**已明确的设计决策：**
- 「继续」不新建端点，复用现有 preflight 端点 + 抽 `preflightAndPrepare` 共享函数。
- 「实时进度」需要后端加 `GetPreparationByCompetition`（现只有按 id 查），故 Task 3 独立。
- sidebar 用 gh-proxy.org 下载 shadcn 原生源码（不手写），`baseColor` 改 blue。

**实现期需实读确认的点（非占位符，已给命令）：**
- Task 2/3 的测试 stub 构造，读 `competition_lifecycle_test.go` 照抄。
- Task 3 的 `Preparation` 字段名、`GetPreparationByCompetition` 接口定义位置。
- Task 7 的 sidebar 组件导出名（`SidebarInset` 等），以下载的 sidebar.tsx 实际导出为准。
- Task 8 的 OpenAPI schema 名（`CompetitionVersionRequest`/`Preparation`）是否已存在。
