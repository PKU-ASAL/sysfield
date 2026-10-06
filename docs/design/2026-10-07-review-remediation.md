# CyberField 审查问题修复与分层整理设计

日期：2026-10-07。状态：用户已确认，七个批次已实施并完成本地验证；结果见 `../operations/2026-10-07-review-remediation.md`。基线：`3719163204ed09191473cd8ef7527456c6bf2a9b`（本地与远端 main 一致）。

## 目标与范围

修复本次 review 的全部五项 P1/P2：切题后无法恢复环境、切题撤销失败遗漏补偿、环境资源清单未挂载、终态与事件非原子提交、OpenAPI 路由漂移。同步改善切题应用用例、HTTP 与 PostgreSQL 类型耦合、前端业务边界、项目文档与检查规范。

保持 Go 模块化单体、core/app/adapter 三层、PostgreSQL、React 18/Vite 及现有 URL/JSON 契约。延续单控制面运行约束；共享锁粒度和多副本协调不在本次优化范围。既有迁移不可修改；如实现需要新增 schema，只追加迁移。没有生产部署、数据清理或历史事件回填操作。

交付为七个可独立审查的代码 PR，每个 PR 带测试证据和相应文档更新。当前文档是设计与批次计划；设计确认后，各批次实施时进一步展开精确测试和代码步骤。

## 方案选择

1. **推荐：按行为边界拆分 PR，先补一致性，再做针对性分层。** 独立前后端任务并行；共享接口变更有依赖顺序。审查范围清楚，容易回滚。
2. 一次性大 PR：减少合并次数，但事务变更、DTO 迁移和格式化混杂，难以定位回归。
3. 仅修缺陷后另开架构项目：最小短期差异，但会继续保留切题逻辑的多处编排，不满足本次同时优化边界的目标。

## PR 1：切题生命周期与可靠撤销

分支建议：`fix/assignment-activation-lifecycle`。

### 应用边界

新增 `internal/app/activate/service.go`、`ports.go` 和单元测试；将 `httpapi/contestant.go` 的切题协调移入应用用例。应用入口接收已认证 `identity.Principal` 和 assignment ID，在应用层核验身份及资源归属；不能只信任 HTTP 传入的 campaign/team 字符串。HTTP 负责解析、调用及错误映射，`cmd/cyberfieldd` 负责装配。

将切题写实现从 `internal/adapter/postgres/reader.go` 移到 `activation_store.go`。从 HTTP `AssignmentReader` 删除写方法和可选接口断言。应用端口显式要求 deadline 及事务结果；不要通过类型断言提供行为不同的降级路径。

### 状态和事务

- 沿用暂停后同 generation、同 subnet 的恢复语义，不把普通切题转换成 reset。
- inactive ready → active pending：清除旧运行结果及失败投影，刷新 deadline；历史事件保留。
- inactive pending → active pending：刷新 deadline。
- 已 active 的重复请求幂等，不清状态、不延长 deadline。
- failed 保持失败，需要管理员显式 reset；切题不提供绕过失败/重建预算的入口。
- 已结束、归档、destroyed 的环境不能因激活复活。deadline 不超过比赛结束时间。
- 同队伍切题使用数据库行锁串行化，并采用一致锁顺序处理比赛状态、队伍和 assignment，与归档的锁顺序核对。
- 一次事务提交旧 assignment inactive、新 assignment active、旧 lease 的 revoked_at、旧接入包失效。任何一步失败，全部回滚。
- 复用 `revoked_at IS NOT NULL AND deregistered_at IS NULL` 作为持久撤销队列，不新增消息队列或 outbox 表。
- 提交后尝试快速删除 peer；请求取消、数据面失败或进程退出不丢失待办，后台继续删除并确认地址释放。同步删除失败可记录诊断，但不能把已提交的切题伪装成未成功。

### 收敛竞争必须处理

单纯清除 ready 不能证明快速 A→B→A 正确。旧 suspend 的外部 Destroy/Delete 若跨越重新激活，可能销毁刚恢复的环境。实施时将激活与相关 suspend/reconcile 临界区纳入同一协调顺序，并在执行副作用前重读版本/active 状态。Sysbox 尚在执行的异步 destroy 必须观察到结束后才能重新 Apply，不能仅靠一次版本检查或进程内锁宣称解决。用可阻塞 actuator 测试固定该交错，再验证真实 Sysbox 路径。

### 验收

- 真实数据库：A ready → B → A 后清旧终态、保留 generation/subnet；撤销与切题同事务，故障注入验证回滚。
- 并发切不同目标后仅一个 active；与归档竞争不会复活；重复激活不延期。
- 收敛测试：完整暂停后恢复，以及延迟 destroy 下快速来回切换，最终 ready 且无迟到删除。
- 提交后取消请求、重启 worker、数据面暂时失败均可最终撤销旧 peer，未确认删除前不释放地址。
- 失败恢复策略、越权、窗口关闭等有应用层测试；HTTP 响应契约保持稳定。

## PR 2：生命周期状态与事件原子提交

分支建议：`fix/atomic-assignment-events`。

修改 `internal/app/reconcile/ports.go`、`executor.go`、`internal/adapter/postgres/assignment_store.go` 和 `event_store.go`。

- CommitReady、CommitFailed、CommitAbandoned、CommitDestroyed 必须同时接收事件；先构造并验证事件，再写数据库。
- PostgreSQL 在同一事务执行版本 CAS、状态更新、相关 subnet/cleanup 修改及事件 INSERT。
- CAS 失败不插事件；事件写入失败回滚全部状态；重试不重复提交。
- 同样检查 CommitRebuild 的状态/事件组合，记录 generation 已提交的事实，不把尚未完成的外部操作描述为完成。
- 抽取支持 pool/tx 的事件 INSERT helper；普通诊断事件保留 Append。不得保留“可选原子接口 + 不安全 fallback”。
- 保持既有取消请求后终态落库语义，并给脱离请求的数据库操作设置有界超时。

验收：真实 PostgreSQL 事件插入故障注入验证 outcome/version/subnet/cleanup 一并回滚；CAS 竞争只产生一条事件；条件快照保持；ready/failed/abandoned/destroyed 全分支覆盖。外部 Apply 与数据库之间的 created 事件属于另一种双写边界，不声称本事务方案提供跨系统 exactly-once。

## PR 3：恢复前端节点资源清单

分支建议：`fix/environment-resource-inventory`。

在 `web/src/features/environments/pages.tsx` 的详情归属校验通过且已开赛分支挂载现有 `EnvironmentInventory`，不新建重复数据请求实现。

复用 15 秒刷新、404 隐藏、502 显示错误、空数组明确空态。先运行现有 `web/tests/vm-inventory.spec.ts` 确认两条红测；修复后验证原有三条，并覆盖空数组、错误比赛归属不请求资源清单、切换 assignment 的数据隔离。

## PR 4：完整 API 契约与双向漂移检查

分支建议：`fix/openapi-route-parity`。

负责 `api/cyberfield.v1.yaml`、`tests/contract`；只读生产路由，避免与 PR 1 同改 server.go。

补齐基线缺失的 17 个操作：管理员列表/邀请/撤销，管理员公告读写和选手公告读取，队伍导入，比赛码读取/生成/重置，平台资源历史/用量/概况，assignment 资源清单，选手切题、榜单及榜单历史。声明真实参数、请求和响应 schema、权限、错误状态；资源清单禁用时的 404 要明确。

使用 Go AST 扫描 HTTP 包中的 `HandleFunc`，提取 `/v1` 的 method/path，与 YAML 双向比对。覆盖条件注册；无法解释的动态注册明确报错，不静默跳过。为漏声明、多声明、条件路由和动态注册编写扫描器测试。保留关键 schema 语义测试及 health/ready 检查。此 PR 不扩展成认证端点重构，也不引入前端类型生成工具。

验收：契约测试和 HTTP 测试通过；与 PR 1 的最终错误响应一致；删除任一声明或加入未声明路由时门禁失败。

## PR 5：HTTP 与存储读模型解耦

分支建议：`refactor/http-storage-boundaries`。依赖 PR 1、PR 2 合并，减少读模型和持久化文件冲突。

- 按职责将查询 DTO 放入应用查询端口，将浏览器身份/session、enrollment、公告、管理员邀请和 access code 数据放入各自应用契约；不创建一个涵盖全部领域的 types 大包。
- HTTP 消费应用层类型和领域错误；PostgreSQL 实现端口并映射 pgx 错误。
- 从生产 HTTP 包移除所有对 `adapter/postgres` 的 import，而不仅替换 ports.go 的局部签名。迁移期间不保留永久类型别名作为假解耦。
- 明确读端口不带写操作。业务规则由应用/领域层表达，事务执行仍在数据库适配器。
- 新增架构测试禁止 HTTP 生产代码依赖 postgres，并保持 core/app 不依赖 adapter 的约束。若应用端口需要共享应用契约，按明确包名列入允许依赖，不能放宽成 app 间任意依赖。
- 计分事务的整体重写不纳入本轮；避免将鉴权与计分原子性拆散来追求形式上的分层。

验收：所有现有 JSON 与授权行为不变；Go 全套、契约、真实数据库和认证浏览器测试通过；架构测试能捕获重新引入 postgres import。

## PR 6：前端平台业务回归 features

分支建议：`refactor/platform-feature-boundaries`。

新增 `web/src/features/platform/admin-management.tsx`、`dashboard.tsx`；从 `web/src/app/AdminApp.tsx` 迁移管理员 CRUD、平台概况请求、状态和业务 UI。app 保留认证门、导航、路由、壳布局及必要路由适配。删除无价值页面包装函数和迁移暴露的死代码，保留现有路由与呈现。

验收：平台导航、本地管理员、普通管理员权限测试通过；覆盖邀请/撤销成功及失败、本地模式不请求管理员邀请接口。先以行为测试保护，再做迁移；不为纯搬文件编写镜像实现的测试。暂不机械拆分所有 pages.tsx。

## PR 7：项目文档、格式与检查门禁

分支建议：`chore/project-guidance-and-quality-gates`。最后合并，格式化以最新 main 为基线。

- 用真实 CyberField 指南替换根 AGENTS.md：Go/PostgreSQL/React 18/Vite、目录归属、应用端口、事务/恢复约束、契约同步、测试与 PR 操作。目前该文件被 .gitignore 明确当作本地参考文件忽略；此批次同步移除这条忽略并将真实指南纳入版本控制。设计文件放在仓库既有 docs/design 中，因为 docs/superpowers 整体被忽略。
- 更新 README、docs/architecture.md 和运行指南中受本轮影响的陈述；旧审查标记修复 PR 和实际验收结果，不提前写“已验证”。
- 前端新增 ESLint flat config、TypeScript 和 React Hooks 基础检查、Prettier；新增 lint、format、format:check 脚本，提交锁文件。
- 生成/第三方 UI 与业务代码边界明确，不靠大量 disable 掩盖已有问题。新增规则先检查现存代码并处理真实错误。
- 机械格式化与语义修正分开提交；不与功能开发同时全仓格式化。
- Makefile 和 `.gitea/workflows/test.yaml` 纳入 lint/format/typecheck；Go 格式检查包含 cmd、internal、tests，修复基线 `internal/adapter/wireguard/client.go` 的格式问题。
- 保留现有 Gitea PostgreSQL 与 E2E jobs，不新建重复 GitHub Actions。

验收：干净 npm ci 后 lint、format:check、typecheck、build、完整 Playwright 全绿；Go 格式、vet、无缓存测试及 Python 测试通过。

## 并行与合并安排

最多同时三个实现 worker，主 agent 负责集成、review 和共享文件。每条分支使用独立 worktree；共享 Docker/WireGuard E2E 串行，不能在同宿主机并行数据面测试。

| 波次 | 可并行工作 | 约束 |
| --- | --- | --- |
| 1 | PR 1 生命周期、PR 2 原子事件、PR 3 清单 | PR 1 独占 reader/activation/HTTP 装配；PR 2 独占 Commit*/事件及 reconcile 端口。涉及共同 executor 文件的改动由主 agent 统一集成，按 PR 2 后 PR 1 合并。 |
| 2 | PR 4 契约、PR 6 前端边界、后端联合验收 | 契约不改生产路由；各自新增测试文件，避免争用大型测试文件。 |
| 3 | PR 5 DTO 解耦 | 在 PR 1/2 最新 main 上实施，与前端可并行。 |
| 4 | PR 7 规范及全量验证 | 单一负责人编辑 Makefile、CI、AGENTS 和依赖锁文件；最后格式化。 |

独立 PR 可提前合并；PR 1、2 如互相依赖共同临界区改造，以明确的 stacked PR 展示，父 PR 先合并，再 rebase 子 PR。不得使用跨 PR 未合入代码却声明 PR 可独立通过。

每个 PR：红测或既有失败证据 → 实现 → 定向检查 → 独立 review → 修正 → 创建/更新 PR → 最终提交检查全绿 → 合并 → 后续分支同步最新 main。用户已授权提交和合并，执行中不再为每次常规提交、push、PR 创建或合并重复请求确认；不绕过分支保护或失败检查。

## 验证与环境

基线：go test/vet/build 通过；Python 228 pass/3 skip；Playwright 69 pass/2 fail；未配置数据库时 PostgreSQL 7 pass/66 skip。已有 CI 提供 PostgreSQL 16 和自托管真实 E2E，数据库跳过不能作为验收。

- 后端：`go test ./... -count=1`、`go vet ./...`、受影响并发包 `go test -race`。
- 数据库：一次性隔离实例上的 `make test-db`，或明确测试专用数据库上的 `make test-integration`；绝不使用生产数据库。
- 前端：build、完整浏览器测试；规范批次加入 lint/format/typecheck。
- 脚本：`python3 -m pytest tests/python tests/e2e/unit -q`。
- 真实链路：单独覆盖切题恢复/快速切题和撤销恢复，再按现有 CI 串行执行 flow/access/observability/recovery；涉及 Firecracker 清单的真实验证使用已配置专项环境，mock 浏览器通过不冒充 VM 实测。

已只读验证 Docker 27.5.1 可通过沙箱提升访问；Gitea 版本接口可达；SSH 可读远端 main。系统 SSH 配置有权限错误，可使用命令级 `ssh -F /dev/null` 绕开，保持严格主机校验，不修改系统文件。未认证 Gitea 仓库 API 返回未找到，创建 PR 前需验证已有安全凭据/平台方式；若缺少认证，只在完成可审查分支后报告这一具体阻塞，不输出任何密钥。

## 回滚与完成标准

每个 PR 可单独 revert；功能与机械格式化提交分开。数据库变更若需要只追加，并保持应用版本兼容，不能靠回滚旧迁移删除审计或比赛数据。

完成标准：五项 review 缺陷均有回归证据；HTTP/storage 与前端边界门禁落地；文档反映真实项目；所有 PR 已按依赖合并且最终 main 验证通过。报告提供 PR 链接、最终 commit、测试通过/跳过范围及仍存在的单实例限制。若外部权限或 CI runner 阻塞，明确区分代码完成、PR 创建和合并状态。
