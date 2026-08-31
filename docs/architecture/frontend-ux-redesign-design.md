# CyberField 前端 UX 重新设计

日期：2026-09-01
状态：已评审通过

## 背景与问题

当前前端是「功能堆叠」出来的，没有统一设计过信息架构。用户反馈的核心问题：

1. **布局**：顶部 tab 切换（场景/比赛/房间），不是常见的 sidebar 布局。
2. **主题**：默认中性灰（primary 无色相），整体黑白反差，难看。
3. **概念混淆**：「初始化比赛」「发布」「部署」「试跑」四个词没有清晰层次，赛题生命周期难理解。
4. **资源残留**：frozen（preflight 失败卡住）和 draft（测试残留）比赛无法清理。
5. **实时进度缺失**：选中 preparing 比赛时不会自动加载并轮询准备进度。

本次系统性重新设计，一次想清楚信息架构、布局、主题、清理语义。

## 信息架构（核心）

赛题生命周期四步，每个概念一个词：

| 概念 | 含义 |
|---|---|
| **场景** | 一道题的定义（发布后进入「场景」列表） |
| **部署** | 从场景创建一场比赛（试跑=1队1题验证，部署=2队2题正式） |
| **比赛** | 一场比赛的实例（有状态、队伍、凭证） |
| **选手** | 拿凭证进房间做题、提交 canary |

**改名/删除：**
- 「初始化比赛」删除——它就是「部署」+「试跑」这两个动作，不再作为独立概念。
- 「选手凭证」不是独立导航，是「比赛详情」里的区块。
- 「房间」不占顶级导航，是比赛详情里点某个准备项进去的沙箱视图。

## Sidebar 布局

顶级导航只有两个：

```
CyberField（管理台）
├── 场景（赛题库）
└── 比赛（比赛列表 + 详情）
```

- 采用 shadcn sidebar 布局（需新增 `components/ui/sidebar.tsx` 及依赖）。
- 管理员登录后进入管理台；选手登录进入房间视图（保持现有 Login 角色分流）。

## 主题（A 蓝青，完整深色）

不是只改 primary，而是整套协调的深色科技风（oklch / 近似 hex）：

| token | light | dark |
|---|---|---|
| background | 白 | `#0b1220`（深蓝黑） |
| card | 白 | `#1e293b` |
| primary | `#2563eb`（蓝） | `#3b82f6` |
| accent | `#0ea5e9`（青） | `#22d3ee` |
| border | `#e2e8f0` | `#334155` |

destroy/destructive 保持红、ready 保持绿（状态语义不变）。

## 场景页

```
[场景] 页
├── 已发布场景列表（表格：场景 ID / 最新 revision / provider / 发布时间 / 操作）
│     └── 操作列：部署（primary）+ 试跑（outline）
├── 拓扑预览（点选场景行后，下方展示节点/链路）
└── + 发布新场景（折叠按钮，点击展开上传表单）
```

「部署」和「试跑」都是「从场景建比赛」的动作，区别只在比赛 kind 和规模：
- 试跑 = 1 队 1 题 trial（验证赛题）。
- 部署 = 2 队 2 题 competition（正式比赛）。

## 比赛页

```
[比赛] 页
├── 比赛列表（表格：ID / 状态 / version / 操作）
│     └── 操作列：废弃（draft/frozen 时显示）
└── 比赛详情（选中后）
    ├── 状态 badge + 生命周期按钮（按状态显示：继续/ready/open/end/destroy/废弃）
    ├── 准备进度（preparing 时实时轮询，自动加载，无需手动刷）
    └── 选手凭证（ready/running 后显示，一队一行 + 轮换按钮）
```

## 资源清理（软删除「废弃」）

竞赛状态机新增 `discarded`（废弃）终态：

```
draft ──废弃──▶ discarded
frozen ──废弃──▶ discarded
frozen ──继续──▶ frozen（重新 preflight）→ preparing → …
```

- **废弃 = 软删除**：标记 `discarded` 状态，从活跃列表隐藏，保留记录和审计（不物理删除）。
- **frozen 同时给「继续」+「废弃」**：继续 = 重新跑 preflight（竞态已修，能过）→ prepare；废弃 = 不想继续了就废弃。
- **draft 只给「废弃」**。
- 列表默认过滤掉 `discarded`（可选「显示已废弃」开关，YAGNI 先不做）。

后端改动：
- `CompetitionState` 加 `CompetitionDiscarded = "discarded"`。
- 新增 `POST /v1/admin/competitions/{competition}/discard` 端点，校验 state ∈ {draft, frozen} 后转 `discarded`（乐观锁 expected_version）。
- 「继续」不需要新端点——现有 preflight 端点已可重跑，前端提供「继续」按钮触发 preflight 轮询 + prepare。

## 实时进度（前端修复）

选中 preparing 比赛时，`select()` 不仅 `getCompetition`，还要：
1. 若比赛 state 是 preparing，自动 `getPreparation` 加载准备项。
2. 启动 2 秒轮询（现有轮询逻辑），直到全部 ready 或 failed。

（根因：当前 `select()` 清空了 preparation 但没重新加载，导致选中 preparing 比赛看不到进度。）

## 变更文件清单

**后端：**
| 文件 | 变更 |
|---|---|
| `internal/domain/competition/competition.go` | 状态机加 `CompetitionDiscarded` + 校验 |
| `internal/domain/competition/service.go` | 加 `Discard` 方法 |
| `internal/transport/httpapi/competition_lifecycle.go` | 加 discard 端点 |
| `internal/transport/httpapi/server.go` | 注册 discard 路由 |
| `internal/infra/postgres/competition.go` 等 | discard 状态持久化（复用 UpdateCompetition） |
| `docs/schemas/openapi.yaml` | discard 端点 schema |

**前端：**
| 文件 | 变更 |
|---|---|
| `apps/web/src/components/ui/sidebar.tsx` | 新增 shadcn sidebar 组件 |
| `apps/web/src/index.css` | A 蓝青完整主题 |
| `apps/web/src/app/App.tsx` | 用 sidebar 布局替代顶部 tab |
| `apps/web/src/app/AdminConsole.tsx` | 拆成场景页/比赛页，废弃按钮、继续按钮、实时进度 |
| `apps/web/src/api/admin.ts` | 加 `discardCompetition`，列表类型加 kind |
| `apps/web/tests/*` | 更新 + 新增测试 |

## 测试

- 后端：discard 端点（draft/frozen → discarded、非法状态 409）、状态机校验。
- 前端：sidebar 导航切换、废弃按钮、继续按钮、实时进度（选中 preparing 自动加载）。
- 端到端：发布 → 部署 → 看进度 → ready → 凭证 → 废弃；frozen 继续走通。
