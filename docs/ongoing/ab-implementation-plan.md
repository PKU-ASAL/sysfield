# A/B 双榜实施计划

状态：基于代码复核形成的分批实施草案，尚未开工；并非所有接口/业务默认值已批准。实现前需确认[总体设计](ab-leaderboards.md)末尾的产品默认值，以及本计划中的指令/范围语义。PR：尚未创建。

**目标：** 保持 A 榜奖励行为不变，接收独立分析模块发布的环境最终扣减比例，异步生成可解释且可恢复的 B 榜。

**架构：** 在现有 sysfield 模块化单体中新增 B 榜领域和用例，使用追加迁移保存指令历史、合并待办和按环境发布的结果。分析模块使用独立服务凭据和 API，不写 PostgreSQL；B 榜按 reward 明细投影，队伍总分和排名在一致查询快照中汇总，不维护易产生丢失更新的队伍总分副本。

**技术栈：** 现有 Go 模块、PostgreSQL/pgx、Go `net/http`、OpenAPI、React/Vite、Playwright。

## 共享前置工作

权限矩阵、服务凭据签发/撤销和管理页面统一由[身份与凭据归并计划](identity-access-consolidation.md)负责。本文 PR 1/3 中相应内容作为集成验收要求，不再重复建设。B 模块保留发布方与目标范围校验、指令幂等和版本、接收窗口与重算职责。读权限与写权限使用独立 scope，默认分别签发；组合凭据只有在两种权限都显式授权时才允许，不能由写权限推导读权限。

## 全局约束

- A 榜既有 flag 奖励、`scoring_policy`、flag 提交事务、重复奖励和有效奖励语义不变。
- SQL migration 只追加，内容及 SHA-256 校验和不可修改。
- `core` 只放纯策略；`app` 只依赖 core、授权/协调共享包和标准库；PostgreSQL、HTTP 和数据库驱动只在 adapter。
- `score_awards.event_id` 是奖励身份；不读取 flag 明文，不让调用方指定 red team 或 payee。
- 环境归属以 Assignment 的精确 Match 成员及红席为准；generation 与 revision 必须匹配。
- 指令比例是该范围的最终比例，不是增量扣分；B 榜重算不在 flag 提交同步路径中，不改变 A 榜结果；共用数据库仍有资源竞争，必须限制连接、查询时间和并发，不能承诺零影响。
- 持久待办合并同一目标更新；后台 worker 并发有界，重复工作幂等，旧计算不能覆盖新版本。
- 只有一个受授权的扣减发布方；服务身份、凭据轮换和目标权限由 PostgreSQL 重新验证。
- Tetragon 保持 `campaigns/observations` 唯一 writer；分析消费不得重置或抢占生产游标，红队 session 溯源没有 B 榜写权限。
- 真实数据面测试只在明确归属、空闲的隔离宿主串行执行。

---

## 代码结构

### 后端新增模块

建议增加：

```text
services/match/internal/core/adjustedscoring/
  policy.go                 # 基点比例、逐 reward 舍入、结果校验
  policy_test.go
services/match/internal/app/adjustedscoring/
  service.go                # 接收指令、发布重算、读取 B 榜
  ports.go                  # issuer、target、award reader、store、coordinator
  service_test.go
services/match/internal/adapter/postgres/
  bscore_*.go                # 新增 B 榜 repository 实现
  bscore_*_test.go
services/match/internal/adapter/httpapi/
  bscore_*.go                # 指令与只读查询 handler
services/match/migrations/
  034_b_score.sql            # 实际编号取实施时最新 migration + 1
```

不得按示例固定 migration 编号；执行前先检查当前分支最高编号并同步 `migrationChecksums`。新业务表的精确字段与唯一约束在 Task 1 设计完成后固定。

现有 `postgres.ScoringStore` 提供奖励账本读取，不增加职责混杂的写方法。B 榜 repository 用窄结构读取有效 award、奖励纳入状态和环境归属。若为依赖注入需要适配，可以在 adapter 内添加一个小型 adapter；不要让 `internal/app/adjustedscoring` 导入 PostgreSQL package。

`main.go` 只装配新用例并启动有界 worker。配置读取保持在 cmd。新增路由必须使用方法+路径字面量并进入 OpenAPI parity。

### 前端与文档

- `apps/match/src/features/dashboards/scoreboard.tsx`：A/B 视图切换或并列视图、比赛范围过滤、快照时间和 pending/stale 状态。
- 新增平台管理 feature：每环境当前比例、接收/应用版本、待办/失败状态；只有有权限的管理员可读运维细节。
- Assignment/观测入口按稳定队伍代号、Match/Assignment 短 ID 和 generation 标识环境；revision 显示为题目版本细节，不当作席位码。
- `apps/match/src/types.ts`：消费者契约类型与 OpenAPI 对齐；使用现有 cookie/CSRF 和 `useResource` 身份边界。
- 实际行为验收后更新 `docs/scoring-and-audit.md`、`docs/operations.md`、API 契约与 `docs/CHANGELOG.md`，删除本 ongoing 计划和任务行。

---

## 数据模型与接口决策

逻辑上只新增三类持久记录：

| 记录 | 作用 |
| --- | --- |
| 扣减目标/历史指令 | 绑定发布方、稳定内部目标、revision/generation 请求上下文、单调版本、最终基点比例、接收时间与可选理由；历史 append-only |
| 重算待办 | 每个 B 榜目标最多一个可合并待办，保存所需的最新指令/输入版本、租约、尝试信息 |
| B 榜环境结果与明细 | 已应用指令版本、reward 输入摘要/版本、各 award 原分/净分/应用比例、环境合计、计算时间与状态 |

推荐对外指令：

```json
{
  "request_id": "source-generated-idempotency-key",
  "target_ref": "bst-...",
  "assignment_id": "assign-...",
  "scenario_revision_id": "sha256:...",
  "generation": 2,
  "version": 12,
  "deduction_basis_points": 700,
  "reason": "可选的面向管理员说明"
}
```

当前 API 草案列出 `request_id`。版本序列应属于**稳定内部扣减目标**，不能因 Assignment 重新导入或 service token 轮换归零。只有目标上下文接口或受控平台配置层解析目标，分析模块不见 `progress_root` 原值。

接口草案列出 `POST /v1/scoring-adjustments`；实现前 OpenAPI 推荐通过 `GET /v1/campaigns/{campaign_id}/scoring-adjustment-targets` 分页读取上下文，并提供 `GET /v1/scoring-adjustments/{request_id}` 查询发布方自己的请求状态；最终字面路由需进入 OpenAPI。该上下文供发布方取得 opaque target ID（若使用）、可写 Assignment、revision、generation、当前版本与 `accept_until`。推荐不接受调用方自造目标身份：上下文 API 返回 opaque `target_ref`，POST 同时提交它和 Assignment/revision/generation，服务端逐项交叉验证。不要让客户端通过遍历 Assignment 猜测 target。

分析读取与扣减写权限分别授权；默认独立凭据，可显式组合。整场分析数据读取是待新增能力，其历史/退休/admin-only 边界须先确认，不能自动套用蓝队路径或绕过现有 chunk 重新授权。

### 请求与重复处理

1. 从当前 bearer credential 解析 service principal，数据库复核 credential 未撤销、签发管理员仍有资格、允许的 `scoring:adjustment:write` scope、指定 campaign 绑定和权威 publisher 身份。
2. 按 request_id 唯一性处理。每个请求都先验证凭据有效；相同身份、同 key、同规范化 payload 返回原接收状态；同 key 不同 payload 为 409。撤销凭据不能通过重放取回成功结果。
3. 新 request_id 要求 `version` 严格高于目标当前版本；旧版本和相同版本的新 key 返回 409，避免重复版本携带歧义 reason。更正通过更高版本提交，比例可下降至 0。
4. 验证比例为整数基点 `0..10000`，环境 Assignment 存在且 campaign/revision/generation 与目标上下文相符。team、Match、red seat 和 payee 从可信关系解析。
5. 一个数据库事务写入历史指令、更新目标当前比例/版本，并 upsert 一个合并重算待办。成功返回 202，区分 `request_version`、当前 `accepted_version` 和 `applied_version`。
6. worker 只领取相应目标待办。若有更新版本，旧任务结束时不得清空新待办或发布旧结果。worker 的 claim 只在短事务持有 B 队列锁，读取 A 基数不反向取得 lifecycle 写锁。

建议错误为：401 无有效身份，403 publisher 无范围权限，404 不存在或不可见环境，400 字段/上下文不合法，409 幂等/版本冲突，429 来源限流（附 Retry-After），503 数据库或接收服务暂不可用。HTTP 错误是否对外区分 403/404 由现有信息泄漏约定决定。

---

## 分批 PR 与任务

每个批次应作为独立、可评审的 PR 提交到 `dev`；是否合并另行授权，不把外部分析规则塞入平台 PR。实施前先完成本文的默认语义确认；确认后将每个任务细化为先失败用例、再最小实现、再验证的步骤。本轮仅规划，不生成业务代码。

### PR 1：冻结边界与平台上下文接口

**目标：** 让独立分析服务可以有权限地询问一个环境当前能向哪个 B 榜范围发布，并锁定比赛策略。

**文件：**

- 修改 `services/match/internal/core/campaign/campaign.go`，新增只服务于 B 榜的配置字段/类型，不复用 `scoring.Policy`。
- 修改 campaign open 的 API wire、`services/match/api/sysfield.v1.yaml`、`services/match/internal/adapter/httpapi/server.go` 与 `services/match/internal/adapter/httpapi/open.go`。
- 在 PostgreSQL campaign state/build/open adapter 与 app 用例中持久化配置，并验证只能在 committed → open 确认一次；旧比赛默认关闭。截止延长/发布方切换是独立审计管理操作，不修改 A 榜策略。
- 新增 service credential scope 常量和专用 campaign-bound 写授权；修改 `services/match/internal/app/credentials/service.go`、`services/match/internal/adapter/postgres/api_credentials.go` 与凭据 HTTP schema，只开放 admin 创建/撤销，不开放 player 自签 service token。
- 新增窄只读 target context endpoint；DTO 只返回 opaque target_ref、合法 Assignment/revision/generation、当前 accepted/applied 版本及 B 榜接收窗口，不返回 progress_root。

**验证：**

- 纯策略/配置测试：关闭功能兼容旧 campaign；启用后配置在 open 时冻结；重开幂等。
- 数据库测试：player、蓝席、team token、普通 service、错误 campaign scope、错误 generation 均不能取得或写入 publisher credential。
- API contract 测试：每个新增路由均在 OpenAPI 中声明且不存在虚假 operation。
- 运维验证：publisher credential 可撤销；轮换后稳定 publisher identity 与目标版本不重置；泄漏时能只撤销一个发布端。

### PR 2：B 榜纯计算与奖励读取

**目标：** 建立 A reward 到环境 B 结果的确定性映射，但没有扣减指令时不改变分数。

**文件：**

- 新增 `core/adjustedscoring` 纯函数和测试。
- 新增 `app/adjustedscoring/ports.go` 的奖励行、环境目标、结果读写接口。
- 新增 PostgreSQL reward reader：显式连接 `score_awards`、`assignments`、Match 红席与目标映射；应用当前 `score_included` 语义；使用稳定 reward event ID；复核 `included_score_awards` 视图列不能假设自动更新。
- 迁移增加每环境结果/award 明细表时，带 campaign、目标和 award FK/唯一键；新迁移及 checksum pin 同 PR。
- 新增 B 榜 snapshot 应用接口，但暂不新增 UI。

**验证：**

- 零扣减时，按纳入状态逐 award 投影与同一个 Repeatable Read snapshot 的 A reward 集合逐行相等、总分相等。
- 10% 示例、0/10000 基点、小额奖励舍入、空奖励、非 flag reward 类型和 int 溢出拒绝测试。
- restore 旧 root 奖励由当前有效目标读取一次；fresh 被排除的旧 reward 不出现在 B 明细。
- 并发 reward 插入与 B 读取使用明确输入快照/摘要，不发布部分读取结果；更新后轮转核对最终收敛，不声称采样后立即反映所有 A 变化。
- 真实一次性 PostgreSQL 集成测试；schema checksum 和迁移只追加。

### PR 3：扣减指令接收与幂等队列

**目标：** 接收有授权的最终比例，限定请求成本并把目标加入持久重算队列。

**文件：**

- 新增 migration 保存 publisher 身份/目标版本、request idempotency/history 与合并待办；版本唯一约束和 request payload digest 由 DB 保证。
- 新增 `app/adjustedscoring` 接收用例、窄 Store port 和专用 `scoring:adjustment:write` action。只接受 campaign-bound Service，B 发布方权限在写事务内复核，普通管理员不能通过一般 IsAdmin 分支直接发送比例。
- 新增 `httpapi/bscore_adjustments.go`，字面路由 `POST /v1/scoring-adjustments`；修改 server assembly 和 OpenAPI。
- 请求体限长、publisher 按来源配置 rate limit、每个 publisher 最大未处理目标数；身份校验先于 idempotency 查询。
- 指令写入不调用 reward reader，不同步做全环境或全榜重算。

**验证：**

- 相同 key/payload 多次 POST 产生一个指令和一个待办；相同 key 不同 payload 冲突。
- revoked/expired credential 即使重放旧 key 也拒绝；低版本与同版本新 key 不能覆盖当前比例。
- 请求体严格拒绝未知字段，包括调用方自填的 team/Match/payee；这些值仅由可信关系推导。
- 超过请求大小、publisher 限流、pool 不可用、事务中途失败均无半条指令/孤儿待办。
- 不存在、generation/revision 不匹配或已被 restore/fresh 替代的请求上下文拒绝。仅退休不应无条件拒绝：如果奖励仍纳入且接收窗口有效，应按目标上下文允许补交；已排除旧进度只保留历史，不影响新目标。
- OpenAPI/路由 parity 和 PostgreSQL 真实并发集成通过。

### PR 4：单目标后台重算与 B 榜 snapshot API

**目标：** 对受影响目标应用当前比例，原子发布明细和环境结果。

**文件：**

- 新增 `app/adjustedscoring/worker.go` 与 bounded runner；在 `services/match/cmd/sysfield-match/main.go` 装配，并受进程 context 控制。
- 新增 PostgreSQL claim/update adapter：按目标 claim lease，限制全局 worker 数，每目标单 worker；租约过期恢复。
- 计算器读取固定的有效 reward 集合和输入指令版本，明细与输入摘要一起发布。短事务内先检查 claim fencing，再校验当前指令和已发现的基数版本；过时结果不覆盖新版本。采样后刚提交的 A 奖励允许在下一轮发现，查询明确显示 basis_observed_at；不能把尚未发现的变化称为已检测 stale。发布不锁 A award/Assignment 行，避免新路径按 B→A 锁顺序与已有 campaign→team→assignment 事务相互等待。
- 第一版不修改 A reward 提交事务，不加 B 表触发器。后台对启用 B 的目标进行有界、轮转的只读基数核对，覆盖新增 award 和 score_included 变化；仅输入摘要改变的目标才入待办。每批限制目标数并记录轮转进度，读取不是全场写入/重算。不要按 max(event_id) 单向扫描：先分配 ID 的事务可能更晚提交。目标发现同时覆盖启用时已有记录、新 Assignment 和历史已纳入奖励。若容量实测不满足延迟预算，再独立评估事务内 dirty 标记；那会引入 A/B 写依赖，不能宣称完全无影响。
- B 快照查询返回统一 snapshot_at、accepted/applied version、pending/stale 状态、按环境明细与队伍 totals。totals 查询时汇总各环境版本，不能维护会丢失更新的可变队伍总分缓存。

**验证：**

- 同环境 1000 个新版本合并成有界待办数；不同环境并行度不超过配置。
- 多实例误启动时 DB claim 保证不重复应用；lease 过期、worker 崩溃、数据库中断可恢复。
- 新指令到达旧任务执行期间时，旧输出不得标成最新或清除待办。
- 两环境并发影响同一队伍，最终汇总等于环境结果之和；无丢失更新。
- reward 新增、旧 reward 排除、restore/fresh 变更都能让 B 结果变为 stale 并最终刷新。
- 历史指令迟到、campaign 自动 archive 后在 `accept_until` 内补交、超过截止拒绝。
- Go 并发代码运行 `go test -race`；DB 集成运行真实一次性 PostgreSQL。

### PR 5：双榜 UI 与运营视图

**目标：** 展示两榜差异、更新延迟和可解释的扣减明细。

**文件：**

- 修改 dashboard HTTP snapshot DTO / OpenAPI，以及 `apps/match/src/types.ts`。
- 修改 `apps/match/src/features/dashboards/scoreboard.tsx`，增加 A/B 视图切换或双列成绩，明确 A 是原始 reward、B 是净分。
- 新增或扩展 `apps/match/src/features/platform` 的 B 榜运营页：按环境查看当前比例、accepted/applied version、待办/失败；不允许任意编辑分数。
- 修改 contestant 环境卡片与 `features/contestant/observations.tsx`，展示红队代号、题目、Match/Assignment 短 ID、generation；不再把 revision SHA 当作蓝席身份。
- 所有资源 key 含 campaign/assignment/身份边界；pending、正常无扣减、stale、failed 分开展示。

**验证：**

- 普通参赛者只看到其比赛公开成绩与授权环境，不见内部 publisher 或可篡改比例字段。
- 管理员总榜与选手总榜 B 数据、明细、快照版本一致。
- 登出/切换 campaign 时旧 B 响应不得覆盖新选择。
- 至少覆盖空榜、A=B、A>B、重算延迟、失败后保留旧 snapshot、同名不同队环境。
- 前端 TypeScript/lint 与 production-preview Playwright 浏览器测试通过。

### PR 6：独立分析模块接入与运行手册

**目标：** 让一个独立分析发布方端到端发布最终扣减比例；不让该模块写 B 榜表。

**文件与前置决策：**

- 独立分析服务的数据读取授权并非现成能力。第一轮联调消费管理员/观察者按现有权限导出的数据；持续自动读取必须单独评审，只读数据与扣减写 scope 分离，默认使用不同凭据，不复用 internal observation writer，也不默认授予全场或跨场景观测。该授权边界尚未确认前，不承诺全自动线上链路。
- 分析模块的 repository/独立服务未在本仓库当前源码中确认；平台 PR 只交付 OpenAPI、target context 和凭据操作说明，不虚构外部代码路径。
- 更新 `docs/operations.md` 与新增/扩展接入运行手册，说明初次授权、rotate/revoke、环境映射、告警评测侧消费进度和补交窗口。
- 运营检查使用平台健康/进度接口；不要调用取证导出脚本或重置 Tetragon/Loki 正式消费者游标作为 detector。

**验证：**

- 使用专用 publisher credential 从分析模块提交 5%→7%→0%，验证是替换而非累加，重放幂等。
- 错误环境、错误 revision/generation、撤销 token、旧版本、超限发布被拒。
- 检测来源重启后从自己的持久 checkpoint 恢复，不覆盖平台正式 canonical/Loki cursor。
- 在隔离环境验证完整链路；记录证据缺失/覆盖未知状态，确保不误报为分析完成。

---

## 计划自审：仍待确认的产品选择

1. **restore/generation 指令范围：**推荐稳定内部 target_ref 跨 restore 保持同版本序列；只接受当前 Assignment/generation 作为新写上下文。旧告警数据由分析方重新汇总后发布高版本最终比例。fresh 创建新 target。此默认值需用户确认。
2. **接收截止：**推荐独立 `accept_until`；Campaign archive 不立即拒绝迟到指令，但截止后拒绝新 request_id，允许已接收待办完成。延长截止需要管理员操作和审计。
3. **多个告警类别：**平台只存一个最终比例，外部分析模块负责所有类别合并及封顶；平台不接受 category-specific multiple sources。每个比赛目标只配置一个最终比例 publisher。
4. **B 榜同分：**推荐相同净分并列，Assignment/reward 到分时间不参与排名，避免扣分重算后的 reached_at 语义混乱。
5. **指令展示：**推荐 `reason` 为可选、长度受限的运营文本；不要求 evidence_ref，接口不访问任意 URL。审计保留 publisher、request/version 与时间。
6. **Service credential 模型：**推荐新增 campaign-scoped scoring-adjustment publisher subject/scope，只有管理员可签发/撤销；不复用无 campaign 边界的通用 e2e service。

### 实施计划覆盖矩阵

| 设计要求 | 覆盖任务 |
| --- | --- |
| A 榜不变、reward 作为 B 基础 | PR 2、PR 4、PR 6 |
| 稳定环境归属、revision/generation 校验 | PR 1、PR 3、PR 6 |
| 独立规则评测与最终比例接口 | PR 1、PR 3、PR 6 |
| POST 不同步重算、局部合并、有界并发 | PR 3、PR 4 |
| 幂等、版本、凭据撤销和范围授权 | PR 1、PR 3 |
| reward 增加与纳入状态变化 | PR 2、PR 4 |
| A/B 一致快照、延迟与故障语义 | PR 4、PR 5 |
| 运营可解释、环境可区分、不能改分 | PR 5、PR 6 |
| 证据/遥测游标隔离及赛后溯源不计分 | PR 6 |
| 迁移、OpenAPI、Race、DB 与浏览器验证 | PR 1–6 各自范围 |

计划有意不包含：平台内 IOC/行为规则执行、跨类别阈值引擎、Kafka/outbox、自由人工改分、赛后 session 自动罚分、B 榜历史趋势和全局逐队重算。

## 首批可执行任务与回归矩阵

以下是确认默认语义后的实现顺序，不是本轮已执行结果。独立分析模块的持续读取授权与规则实现作为第二条工作线，平台无需等待它即可用模拟指令验证 B 榜。

- [ ] 固定 target/ref、reset/restore/fresh、接收截止和并列排名语义，统一更新两个设计文档和 OpenAPI 草案。
- [ ] 为 `core/adjustedscoring` 添加纯函数失败测试，再实现整数运算。建议入口 `NetScore(award int64, deductionBPS int) (int64, error)`；输入奖励范围沿用原 int32 分值，合计用 int64，JSON 整数范围明确受限，不引入浮点计算。
- [ ] 在新迁移中建立 B 配置、目标状态、幂等指令与结果表；上述三类逻辑记录可拆为需要的物理表。上下文 API 所需目标注册表必须在 PR 1 同时交付，不能依赖 PR 2 尚未存在的表。
- [ ] 先验证 service credential 的拒绝矩阵，再实现 campaign-bound publisher 签发与写事务复核；TokenID 只用于凭据追踪，不作版本命名空间。
- [ ] 先通过零比例、restore/fresh、纳入排除的真实数据库测试，再接收扣减指令。
- [ ] 先证明同一目标队列合并与旧任务不能覆盖，再启用后台 worker 和奖励轮转核对。
- [ ] B snapshot 只返回当前环境结果投影；A 的 snapshot DTO 和 reached_at 逻辑保持原样。
- [ ] 后端接口稳定后添加双榜、明细和身份显示的浏览器回归，不在 router 中重复拉取奖励/告警。
- [ ] 最后接一个外部分析来源，记录实际延迟、DB 查询耗时、待办年龄和恢复结果；未做此步骤不宣称分析到 B 榜已实机验收。

纯函数测试示例（拟新增，未写入源码）：

```go
func TestNetScore(t *testing.T) {
    for _, tc := range []struct {
        award int64
        bps int
        want int64
    }{
        {400, 0, 400},
        {400, 1000, 360},
        {600, 2000, 480},
        {1, 5000, 1},
        {1, 10000, 0},
        {2147483647, 0, 2147483647},
    } {
        got, err := NetScore(tc.award, tc.bps)
        if err != nil || got != tc.want {
            t.Fatalf("award=%d bps=%d: got=%d err=%v want=%d", tc.award, tc.bps, got, err, tc.want)
        }
    }
    for _, tc := range []struct { award int64; bps int }{
        {-1, 0}, {1, -1}, {1, 10001}, {2147483648, 0},
    } {
        if _, err := NetScore(tc.award, tc.bps); err == nil {
            t.Fatalf("invalid input accepted: %+v", tc)
        }
    }
}
```

此测试对应建议的非负四舍五入：验证输入后，`(award * int64(10000-bps) + 5000) / 10000`。int32 非负 award 上界保证 int64 中间值不溢出；队伍汇总还需独立检验 sum 溢出/JSON 精度边界。

| 数据库/用例测试 | 输入或故障注入 | 必须得到的结果 |
| --- | --- | --- |
| 指令替换 | version 1=500、version 2=700、version 3=0 | 最终 0，不是 1200；历史三条可追溯 |
| 幂等 | 同 key 并发 32 次；同 key 换比例 | 一条指令、一个目标待办；换比例 409 |
| 顺序 | v10 先提交，v9 后提交；相同版本新 key | v10 保留，旧版/冲突拒绝 |
| 轮换 | 同 publisher 新 token；另 publisher 未授权 | 版本接续；未授权 publisher 拒绝，不复用旧 key 越权 |
| 生命周期 | G0 接收后 reset；restore 新 ID；fresh 新进度 | 旧比例不因 reset/restore 清零；fresh 不混用旧目标 |
| 退休保分 | 环境已退休但旧 award 仍纳入，未过 accept_until | 允许符合上下文的补交；不要求运行环境 active |
| 自动归档 | 过比赛结束，归档已发生，但接收窗口未结束 | 仍可接收；超过 accept_until 拒绝新指令 |
| 奖励变化 | 指令先到、奖后到；较小 event_id 晚提交；score_included 改变 | 轮转核对最终发现并局部刷新，不永久漏奖 |
| 领取故障 | claim 后进程退出、租约到期、旧 worker 晚完成 | 新 worker 可接续；旧 fencing token 不能发布 |
| 数据库故障 | 写 history 后队列写失败；结果明细写一半失败 | 整个事务回滚；旧完整快照仍可读 |
| 归属 | 同名题目两个 Match；跨 campaign 的 publisher | 只更新目标红席环境；跨范围拒绝 |
| 负载 | 一个环境连续更新，另一环境也有待办 | 队列行数有界，其他环境不饥饿，最大等待可观察 |
| 同分 | 两队净分相同、重算完成时间不同 | 并列名次，与 worker 执行速度无关 |

### 实施时运行的命令

每个批次先运行新增包/文件涉及的聚焦测试，再扩展；以下是最终交付检查集合，当前文档规划阶段没有执行这些业务测试。

```sh
cd services/match
# 新包建立后先验证纯策略与用例，再验证 HTTP/auth adapter。
go test ./internal/core/adjustedscoring ./internal/app/adjustedscoring -count=1
go test ./internal/adapter/httpapi ./internal/adapter/authentication -count=1
go test ./tests/contract/... ./tests/architecture/... -count=1
go test -race ./internal/app/adjustedscoring -count=1
```

回到仓库根，数据库测试必须由一次性实例支持，不能把缺环境变量的 skip 当作通过：

```sh
make test-db
GOFLAGS=-race make test-db
make build
make check
make test-unit
python3 -m pytest tests/python tests/e2e/unit -q
pnpm --filter @sysfield/match test:browser
pnpm --filter @sysfield/match format:check
pnpm check:docs
```

吞吐验收记录 enabled 目标数、轮转周期、目标输入规模与单次查询耗时，不先承诺任意规模都在固定秒数内刷新。默认建议从单 worker、有限 batch 起步，开启后使用独立连接预算、SQL/请求超时；饱和时返回可重试状态并保留已接受请求。

## 本轮实现与限制

2026-11-16：PR 2 分支 ed6f85fe、PR 3 分支 3e0808b0、PR 4 dec5ef4e 及 reset 身份修正，PR 5 界面与身份字段已实现。具体实现使用原 Assignment 上下文，不增加对外 target_ref；内部沿用 progress_root。B 配置由独立审计接口管理，未改 open 冻结逻辑。后台采用单 worker、短事务行锁和有界轮转，不新增 lease 协议。

验证：Go 全套、vet、真实 PostgreSQL 与 race、42 项相关浏览器测试、TypeScript/lint/format。全量浏览器曾因执行中断未完成，不宣称全量通过。独立审查代理未收到任务正文，未产生审查结论。待补：更多 restore/fresh、截止及故障恢复矩阵和真实负载验收；PR 6 未实施。
