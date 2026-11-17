# B 榜扣减指令接口草案

状态：讨论稿，不是现有 API 契约；字段、认证和 generation 语义需在实施前定稿。整体职责见[A/B 双榜与独立分析模块](ab-leaderboards.md)。

## 设计目标

分析与评测模块已经完成告警聚合和策略判定，只向 sysfield 提交某环境的**当前最终扣减比例**。sysfield 不接收告警事件来计算阈值，不接受增量扣分，也不改写 A 榜奖励。

## 建议请求

```http
POST /v1/scoring-adjustments
Authorization: Bearer <dedicated service credential>
Content-Type: application/json
```

```json
{
  "request_id": "publisher-event-000123",
  "target_ref": "bst-example",
  "assignment_id": "assign-example",
  "scenario_revision_id": "sha256:example",
  "generation": 2,
  "objective_key": "customer-records",
  "version": 3,
  "deduction_basis_points": 700
}
```

含义：该指令发布方为指定环境中的 `customer-records` 目标给出第 3 版最终比例 7%。省略 `objective_key` 时更新环境默认比例；objective 请求设置 `use_environment_default=true` 可恢复该目标使用环境默认比例。比例替代此前生效值，不与旧比例相加。整数基点避免浮点输入；`0` 表示明确免扣。

## 字段约束

| 字段 | 规则 |
| --- | --- |
| `request_id` | 发布方命名空间内幂等键；相同 key、相同 body 返回原结果，相同 key、不同 body 返回冲突 |
| `target_ref` | 推荐新增：由受授权上下文查询返回的 opaque 目标引用；平台仍交叉验证 Assignment/revision/generation，不以该值单独授予权限 |
| `assignment_id` | 平台用来解析当前/历史环境和 Match 红席，不接受调用方提供 team、Match 或 payee |
| `scenario_revision_id` | 必须与该环境的不可变 revision 精确一致 |
| `generation` | 必须绑定要评估的环境代次；接受历史代次指令的窗口和重导入映射尚未定稿 |
| `version` | 在平台解析出的扣减目标上单调递增；不随凭据轮换或发布方更换归零，旧版不能覆盖新版 |
| `deduction_basis_points` | 范围暂定为 0–10000，即 0–100%；实际类别叠加与比赛封顶由外部分析模块执行，平台只校验数值范围 |

来源身份由独立 service credential 解析，不接受 body 中自报 `source_id`。凭据只授权指定比赛或环境范围。平台校验 assignment/revision/generation 关系并从当前 Match 红席解析受影响队伍。

`rule_id`、告警数量、原因文本和证据引用可由分析系统在外部保存。它们不是此计分接口的必填字段。接口可接受可选 `reason` 文本用于展示；后续可添加结构化证据引用，但不以其存在作为接收前提，不把它作为本地阈值计算输入，也不自动抓取任意外部 URL。

## 响应语义

```http
202 Accepted
```

```json
{
  "request_id": "publisher-event-000123",
  "request_version": 3,
  "accepted_version": 3,
  "applied_version": 2,
  "deduction_basis_points": 700,
  "recalculation": "pending"
}
```

`202` 表示指令已持久接受且目标范围待重新计算，不表示 B 榜已更新。后台应用后通过查询接口返回 `applied_version`、计算时间和结果状态。

每次请求先检查当前服务身份与授权，包括重放请求；授权通过后优先检查 request_id：已接受请求的原样重放返回原接收结果，即使当前已有更高版本，也不重新应用。新 request_id 的版本必须大于当前值；低版本新请求返回 409 stale_version，同版本新请求返回 409 version_conflict。合法更正使用更高版本，可降低至 0。响应还应返回当前 accepted/applied 版本，区分原请求被接受与其是否仍是当前版本。

建议错误语义：未认证 401、超出发布范围 403、不可访问目标 404、无效字段或环境版本关系 400、幂等键/版本冲突 409、来源限流 429（Retry-After）、暂时不可用 503。具体错误码与参数长度限制在 OpenAPI 定稿时统一。

## 局部重算

同一数据库事务保存指令并标记一个目标范围待处理。待办按扣减目标合并，不按每次 POST 创建独立重算。受限 worker 只读取受影响范围的有效 A 榜奖励，原子发布该环境的 award 明细和环境总分；不更新其他队伍的分数或单独的队伍总分副本。队伍名次由 B 榜查询根据最新已发布总分排序。

重算发布前校验输入指令版本和奖励/纳入快照版本。处理期间若有更高指令或奖励集合变化，保留待办再计算；旧工作结果不能覆盖新输入。POST 不等待分析、读取所有日志或同步重算全场。

## 待定的 API 语义

- restore 重导入下，新 Assignment 指令如何更新原有奖励对应的 B 明细。
- reset 期间与旧 generation 迟到的版本如何排序；generation 切换后旧 detector 是否仍可补交。
- 推荐版本计数在稳定目标上跨 reset/restore 连续，fresh 开新目标；这项业务语义仍待确认。
- 服务凭据轮换、发布方更换和多分析实例的单一权威约束。
- 结算截止后是否仍接受更高版本，以及更正后最终快照的发布方式。

以上问题确定后再写入 `services/match/api/sysfield.v1.yaml` 并添加消费者契约测试；此草案在此之前不构成客户端承诺。

## 代码复核补充

当前 service 凭据不支持此 scope 与 campaign 绑定，实施须同步扩展签发与查询授权，不能只注册 POST。建议增加只读目标上下文接口，返回 opaque target_id、最新可写 Assignment/generation、当前版本和接收截止时间；POST 精确绑定这些上下文，避免 restore/reset 后不同目标的结果互相覆盖。该 target_id 是现有奖励继承关系的外部引用，不改变计分单位。

`202` 响应区分 request_version、当前 accepted_version 和 applied_version；重复请求返回原接收事实及当前状态，不重新排队。第一版要求新 request_id 的 version 严格大于当前值；同一版本换 request_id 一律返回 409，避免“相同内容是否包含 reason”等歧义。已知 request_id 原样重放在当前授权有效时可返回原结果，不受接收窗口结束影响；撤销凭据仍拒绝。

归档不等于停止接收扣减：配置独立 accept_until。后台局部结果只保存环境/award 明细，队伍总分查询时汇总。具体任务和测试见[实施计划](ab-implementation-plan.md)；整体设计末尾的推荐语义尚需确认。
