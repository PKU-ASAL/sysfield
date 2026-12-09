---
title: 计分与审计
description: 提交如何被处理、审计、计分，以及 A/B 榜、检查点与分页导出。
---

# 计分、提交审计与队伍进度

计分资格与席位规则见[比赛模型](competition-model.md)，本页说明提交处理、审计和管理员读模型。

## 并发提交与审计

提交仍同步返回最终结果，不引入队列。浏览器与 Agent 共用 `(campaign_id, team_id)` 提交预算：每分钟补充 60 个名额，最多短时突发 10 次；每队同时执行最多 2 次，全 API 进程最多 64 次。预算不足返回 429，全局/并发容量不足返回 503；均提供 Retry-After，客户端应退避重试。

限流 key 空间最多 10000 项，过期清理频率有界。它是单实例进程保护，重启会重置预算；不作为持久比赛额度。宿主 nginx 示例另有 IP 速率、连接数及慢连接保护；同一校园出口可能共享 IP，部署应按真实并发调整入口限额。

进入计分事务后，按既有 campaign→team→assignment 锁顺序协调；不同环境可并行，同环境与 reset/关闭操作串行。Agent 提交在 Assignment 锁内再次确认凭据仍未撤销，且目标仍为 active、ready 的当前 generation，关闭认证到提交之间的切换竞态；不满足时记为 `denied`，不判 flag。随后批量读取当前 generation 的目标摘要，数据库唯一约束保证跨 generation 的同一目标只奖励一次。锁等待最多 2 秒、语句最多 5 秒，HTTP 处理上下文最多 7 秒；超时不返回普通判错。

`030_submission_audit.sql` 新增追加式提交记录，正确、重复、错误、已授权但比赛关闭/赛题锁定均持久保存；正确奖励与审计同事务提交，审计插入失败会回滚奖励。每次已处理提交通过 X-Submission-ID 响应头返回独立标识，成功 JSON 同时含 submission_id；业务拒绝仍使用统一错误响应；重复请求是独立尝试，不重复奖励。不存储明文 flag。

未认证、跨权限拒绝、无效格式或入口限流拒绝属于接入拒绝，通过入口状态与计数观察（入口访问日志按调用者标注，见[Web 入口与审计](../guides/web-entrance.md#web-访问审计)），不保证写业务审计表；数据库故障和网络丢失也不能承诺返回结果。当前审计不会补齐功能上线前的错误提交历史。

管理员使用 `GET /v1/campaigns/{campaign_id}/submissions`，可按 team_id 筛选，以 next 作为下次 before 进行时间/ID 稳定分页；每页最多 100 条。接口不暴露输入摘要。`GET /v1/platform/submission-pressure` 显示本进程执行并发、容量、累计准入与拒绝，无 user/team 指标标签。性能排查同时检查 PostgreSQL 锁等待和连接池使用情况。

错误值若精确匹配同一比赛另一红席队伍的当前、非退休环境 flag，保存管理员可见的 foreign_team_id。此匹配不改变选手错误响应，不自动扣分或封号；历史代次不据此认定跨队异常。摘要有索引，不扫描所有场景明文。界面红色只是待核查线索。

选手环境页只读展示提交状态，提交由 Agent/CLI 完成。历史每页重新校验当前红席、成员关系及凭据代次，按时间和记录 ID 倒序分页。恢复进度重导入时可读取同一可见进度链的历史，重新开始模式不显示旧链；计分点只返回序号，不暴露内部目标名或输入摘要。

`complete_since` 使用 `030_submission_audit.sql` 的实际应用时间作为完整记录起点，空历史也返回同一起点。此前仅能从已有计分事件恢复正确及重复提交，不能补出未记录的错误提交；未知环境代次或计分点保持空值。

归档取证增加提交记录但不包含输入摘要，并在 `data/flag_submission_history_metadata.jsonl` 中保存比赛 ID 和完整记录起点。保留期限由实例取证策略管理，本阶段不自动删除历史审计。

## 验证与容量

一次性 PostgreSQL 集成测试覆盖 16 次同目标并发、8 队/64 次并发、重复计分、普通错误及审计写失败回滚；race 覆盖准入释放和限流。负载测试报告本次执行耗时、吞吐及最大延迟，只能说明该测试宿主与负载，不代表生产容量或真实数据面验收。

生产发布前应在明确归属的隔离实例上同时运行管理员查询/导出与多队提交，记录 p95/p99、429/503、锁等待和连接等待，按实际规格调整准入参数。没有压测证据前不提高并发默认值。后续通知/分析任务可采用同事务 outbox；异步判定需另定受理/轮询及资格检查语义。

## 管理员队伍进度

比赛概览的“队伍进度”页签按队伍分页展示：队名、稳定 ID、激活状态，以及每题的完成数和环境状态。未分配与未完成分别显示；无固定席位的 Adversarial 队伍显示等待配对。按队名或 ID 搜索，展开队伍后按 Match 查看逐题泳道。多个对局不会合并为一个伪造环境。

基础只读接口是 `GET /v1/campaigns/{campaign_id}/team-progress`，仅管理员可访问。每页最多 50 支队伍，after 是上一页最后队伍 ID；search 搜索队名或 ID。每次读取使用 PostgreSQL Repeatable Read 快照和固定批量查询，包含当前 Match 成员、精确 Assignment、全部计分目标及发布决策，不逐队逐题请求后端。不同分页请求对应不同快照，界面注明快照时间。

检查点对应计分 objective，不是 SLA 或容器健康检查。绿勾表示当前进度谱系已有有效奖励，灰色表示未完成；环境 reset 不清空已完成目标，restore/fresh 重导入沿用既有 progress_root 语义。详情分别显示当前 generation 和实际奖励代次，历史奖励缺代次时不猜测。蓝席与观察者查看对应 Match 红席成绩，不提供提交能力。

红色异常提示来自已持久记录的同场跨队 flag 匹配，独立于绿灰完成状态。蓝席/观察者泳道上的异常属于该对局红席，点击查看红席提交审计；队伍行“提交记录”显示该队自己的记录。异常不自动扣分或定性作弊，不包含 flag 内容。

环境状态由持久的 active、outcome、暂停与清理字段投影，不发 Sysbox 请求；需要实时资源细节时进入精确 Assignment 的环境页。退役历史不混入当前泳道；完整历史仍在环境、审计及归档中。页面隐藏时停止轮询，查询失败明确显示错误，不能把失败表现为正常零进度。

“导出当前页 CSV”仅导出当前筛选与分页中的对局环境汇总，不等于全比赛取证包。字段包含 schema_version、snapshot_at、campaign_id、team_id、队名、Match、席位、Assignment、revision、generation、完成数和异常数。表格公式前缀经过转义，队名不能作为数据关联键。完整历史/证据仍使用归档导出。

管理员在队伍页可更正队名，提交 expected_name 进行乐观校验；冲突要求刷新，不静默覆盖。仅 committed/open 接受更正，队伍 ID、账号绑定、席位、成绩和环境不变。`031_team_name_history.sql` 为身份事件增加修改前后值，归档包含这些名称变更事实。

## 榜单一致性快照

管理员使用 `GET /v1/scoreboard/snapshot?campaign_id=...`，选手使用
`GET /v1/contestant/scoreboard/snapshot`。选手比赛范围由当前身份确定，不接受调用者切换比赛。
响应包含 `campaign_id`、`snapshot_at`、`standings` 和 `series`。

读取在只读 REPEATABLE READ 事务中建立快照，批量读取计分红席队伍和有效奖励；
业务数据查询固定为两次，另有一次快照时间查询，不随队伍数增加。事务结束后再计算
累计曲线、总分、达分时间和名次。零分队伍保留，不伪造奖励事件；排除的奖励不进入总分或曲线。
历史使用完整有效奖励，不以 LIMIT 截断积分。当前没有曲线降采样或缓存，响应大小随奖励数增长。

前端一次刷新取得整份快照；失败时保留上一份完整数据。旧榜单和历史接口保留，
但两次独立 HTTP 请求仍不能共享快照。无需数据库迁移。

## 开赛计分策略与锁分

管理员在比赛列表的“开赛”对话框选择固定分或动态衰减。动态界面默认最低分比例 90%、
半衰队伍数 5；比例可设为 0–100 的整数，半衰队伍数为 1–1000000 的整数。
开赛请求的 `scoring_policy` 与 committed → open 状态变更原子保存，开赛后不能修改。
旧客户端省略策略仍采用固定分；迁移不会改变已开赛比赛和历史奖励。
重复开赛请求若显式指定不同策略，返回 409；相同策略或省略策略可重试。

设基础分为 B、最低分比例为 P、此前有效解出队伍数为 N、半衰队伍数为 H：

```text
awarded_score = round(B × P/100 + B × (1-P/100) × 2^(-N/H))
```

采用非负数四舍五入，首次解出拿基础分。比例下限在取整前计算；因此小基础分的整数奖励
可能落在该比例两侧最近的整数。奖励一经提交不追溯重算，也不保证所有队伍分数不同。

计数范围是同一比赛、不可变赛题 revision 和 objective。通过当前 generation 的 flag 校验后，
先查 progress_root 奖励去重，再在原计分事务中锁目标计数行，分配顺序并记录策略、基础分、
锁定分和时间。解出记录、计数、奖励及提交审计一起提交或回滚，不用内存锁协调跨队提交。
错误或重复提交不增加计数；重复正确提交返回原奖励，而不是基础分。

reset 不重新计数。相同 revision 的 restore 重导入沿用原奖励；fresh 重导入允许新进度完成并
重新计入当前成绩，但该队复用首次锁定分、不再占一个解出人数，达分时间使用新奖励时间。
退休或排除历史成绩不倒退解出人数；不同 revision 有独立计数。
新增表由追加迁移 `033_locked_flag_scoring.sql` 创建，升级按常规迁移/备份流程执行。

验证包含真实一次性 PostgreSQL 的 12 队并发解出、重复提交、审计失败回滚、策略冻结、
generation 重置与 restore/fresh 重导入；不代表已经部署到生产。

## B 榜派生成绩

独立检测服务的周期评分入口为 `scripts.blue_team.detection_bscore`，读取逐代
告警及本节的计分目标与奖励，通过现有调整接口发布。状态、部署和限制见
[独立告警服务](detection.md)。

A 榜奖励保持原样。B 榜接收指定比赛服务发布的环境默认比例和可选 objective 覆盖，逐 reward 非负四舍五入计算净分，
同净分并列，不使用分析处理速度决定名次。环境详情区分已接收比例和已应用比例。

管理员通过比赛 B 榜配置发布服务身份和 `accept_until`；配置变更有独立审计，不改变 A 榜策略。
比赛归档后仍可在此截止前补交。发布方凭据必须绑定比赛且拥有 `scoring:adjustment:write`；
提交 `POST /v1/scoring-adjustments`，包括 request_id、assignment_id、scenario_revision_id、generation、
单调 version 和必填的 0–10000 `deduction_basis_points`。可选 `objective_key` 将比例限定到一个记分点；省略时更新环境默认比例。700 表示最终扣 7%，不与此前比例相加；objective 显式设为 0 表示免扣，`use_environment_default=true` 且比例为 0 则恢复该环境默认值。环境和每个 objective 使用各自单调版本，并在同一进度跨 generation 延续。
原样重试幂等，旧版本和改变内容的重复键拒绝；更正使用更高版本，可降为 0。

后台单 worker 每 3 秒最多处理 20 个目标，单轮限时 10 秒，数据库短事务领取和发布结果。
同时轮转核对奖励变化，A 提交不依赖 B 事务；延迟随目标数量与数据库耗时变化，不承诺固定 SLA。
reset/restore 沿用现有进度对应的比例与版本；fresh 的旧成绩按 A 的纳入规则排除。
新指令须提供当前可写环境上下文，历史原样重试仅返回原接收事实。

读取 B 榜目标（`GET /v1/campaigns/{id}/b-score/targets`）、快照（`GET /v1/b-score/snapshot`）和环境运行摘要
（`GET /v1/assignments/{id}/runtime`）的服务使用比赛级 `scoring:read` 凭据：必须绑定比赛，不能绑定队伍、Assignment 或 generation，
只能读本场比赛，不能写。运行摘要给服务的是精简视图（每个代次的 `diagnosis` 和 `has_runtime`），不含 worker、拓扑名、运行操作和重置详情；
管理员仍得到完整视图。比赛级的 `scoring:adjustment:write` 和 `analysis:observations:read` 不再顺带读取目标或快照；绑定蓝队席位的
`scoring:adjustment:write` 服务仍只读自己席位的目标。评分服务因此只需要一张服务凭据（`scoring:read` 加 `scoring:adjustment:write`，
`publisher` 取这张凭据的服务身份），不再使用管理员浏览器 session。

管理员和服务读取可查看 objective 扣减状态；参赛者只查看授权成绩明细，不返回内部 objective 扣减管理记录。列表显示计算时间、基数观察时间及 pending/stale/no_instruction 状态。它们不证明外部检测完整，
缺少指令不等于检测正常。B 查询在一致数据库快照中汇总环境结果，不修改 A 奖励。

## 榜单快照 HTTP 入口

管理员 A 榜使用 `GET /v1/scoreboard/snapshot?campaign_id={campaign_id}`，B 榜使用 `GET /v1/b-score/snapshot?campaign_id={campaign_id}`。B 榜必须提供非空 campaign_id，缺失返回 400；不再提供比赛嵌套的旧快照路径。B 榜保留原有参与者和受限服务授权，所有请求仍由后端核对范围。

选手使用 `/v1/contestant/scoreboard/snapshot` 和 `/v1/contestant/b-score/snapshot`，比赛身份来自当前会话。B 榜 `after`、`limit` 分页参数与返回结构不变；`config`、`targets` 仍位于 `/v1/campaigns/{campaign_id}/b-score/` 下。
