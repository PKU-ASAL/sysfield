# CyberField 内部计分模块迁移实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task.

**目标：** 移除 CTFd，将提交、解题、动态分值和榜单收归 CyberField，并为未来 SLA/溯源评分保留简单的评分事件扩展点。

**架构：** CyberField 继续以 assignment 和 canary 作为权威数据。计分模块接收经过归属校验的评分事件，在 PostgreSQL 事务中按 `(assignment_id, scoring_key)` 幂等写入不可变 awarded_score；榜单和历史曲线只读取内部账本。评分规则初期实现固定分和解题时锁定的衰减分，未来 SLA/溯源通过事件类型接入，不增加独立工作流。

**技术栈：** Go app/core、PostgreSQL/pgx、标准库 HTTP、React/Vite。

## 全局约束

- 解题成功时锁定分值，已发放分数永不回溯。
- 同一 assignment 同一 scoring_key 至多产生一次得分。
- 比赛窗口和归档状态由 CyberField 判定。
- flag 明文只在请求处理期间存在，不写入评分表。
- CTFd 不再是任何运行时依赖；迁移完成后删除其 Compose、插件、客户端、token 和脚本。
- SLA/溯源只预留事件类型和元数据边界，不提前实现复杂规则。

### Task 1: 内部评分核心和数据库账本

**文件：** `internal/core/scoring/`、`internal/app/scoring/`、`migrations/014_scoring.sql`、`internal/adapter/postgres/scoring_store.go`、迁移 checksum 测试。

- 定义 `Event{CampaignID, AssignmentID, ScoringKey, Kind, BaseScore, OccurredAt, Metadata}`、`Award{AwardedScore, FirstSolve}` 和 `Rule` 接口。
- 实现 `LockedDynamicRule`：根据同一 scoring_key 已完成数量计算当前分值，结果只在首次成功事件中锁定。
- PostgreSQL 建立 `scoring_events`（幂等键、事件类型、元数据、时间）和 `score_awards`（不可变得分）表；唯一约束覆盖 assignment/scoring_key。
- 用事务和 `INSERT ... ON CONFLICT` 保证并发提交只有一个得分。
- 为固定分、动态分、重复提交、并发提交、归档拒绝写失败测试，先运行失败测试再实现。

### Task 2: 提交接口切换到内部计分

**文件：** `internal/adapter/httpapi/submit.go`、`ports.go`、`server.go`、`wire.go`、提交测试。

- 删除 `ctfdSource.Attempt`、`teamTokenStore` 读取和 CTFd captain token 依赖。
- 通过 `identifyValue` 校验 flag 归属后调用 scoring service；检查比赛窗口和 assignment 所属队伍。
- 返回 `correct`、`incorrect`、`already_solved`、`closed`，错误提交可按队伍/assignment 限流并写审计事件。
- 保留内部 `/v1/verify-flag` 仅供需要的内部调用，移除 `/v1/ctfd/verify`。

### Task 3: 内部榜单和曲线

**文件：** `internal/adapter/httpapi/dashboard.go`、`contestant.go`、新增 scoring read repository、`internal/adapter/dashboards/ctfd.go` 删除、榜单测试。

- 榜单按 campaign 过滤，依据 `score_awards.awarded_score` 聚合。
- 明确并列排序：总分降序、最后得分时间升序、队伍标识升序。
- 历史曲线按 awarded_at 累加，归档后结果不变。
- 管理端和选手端端点保持现有 JSON 形状，替换数据源而不改变页面契约。

### Task 4: 接入包去除 CTFd 中转

**文件：** `internal/adapter/httpapi/package.go`、`app/provision`、`access` 端口、前端下载页、数据库迁移。

- 接入包直接调用 CyberField access service 获取 WireGuard 配置和 assignment 任务。
- 删除 captain、team token、challenge 映射和 CTFd access plugin 调用。
- 包下载继续支持 `wg0.conf`、`AGENTS.md`、ZIP；不改变 OAuth session 边界。
- 删除 `team_tokens` 表及其 store（新增迁移只删除不再使用的数据，保留历史迁移不可编辑）。

### Task 5: 比赛生命周期和前端清理

**文件：** `build.go`、`open.go`、`scoring.go`、前端 scoreboard/submit UI、OpenAPI、浏览器测试。

- 创建和开赛不再同步外部题目；删除 scoring sync endpoint 和前端错误提示。
- 选手单题工作区增加提交入口和结果状态。
- 动态分值和归档行为加入浏览器测试。

### Task 6: 删除 CTFd 和部署清理

**文件：** `cmd/cyberfieldd/main.go`、`deploy/compose.yaml`、`deploy/ctfd/`、`.env.example`、`scripts/ctfd.py`、Makefile、文档、Go/Python 测试。

- 删除 CTFd 服务、Redis、插件、客户端、旧环境变量和同步脚本。
- 删除仅服务 CTFd 的 dashboard adapter 与旧测试；更新 Makefile 和运维文档。
- 保留平台 PostgreSQL；CTFd SQLite/卷作为一次性运维清理对象，不参与 CyberField 备份。

### Task 7: 全量验证和数据清理

- 运行 `go vet ./...`、`go test ./...`、Python 测试、前端 check/build/browser。
- 新建临时 PostgreSQL 验证并发幂等、动态分值和归档。
- 先备份平台 PostgreSQL，再停止并删除 CTFd 容器和卷；不删除 CyberField PostgreSQL 或比赛环境。
- 验证 `make health`、OAuth、提交、榜单、接入包下载和无 CTFd 容器状态。
