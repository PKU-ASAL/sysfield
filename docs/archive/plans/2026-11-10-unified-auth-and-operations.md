# 统一认证、参赛身份与管理工作区实施计划

> 归档说明：本页保留 2026-11-10 的计划基线。三个里程碑已于 2026-11-11 合入 dev；
> 现行行为见[比赛模型](../../competition.md)、[并发提交与审计](../../submission-audit.md)、
> [管理员队伍进度](../../team-progress.md)和[运维指南](../../operations.md)，不要按本页任务清单执行。

计划时状态：三个里程碑均已实现，分别在独立分支验证与评审；当时尚未合并发布。最初代码基线：`ad821b19`（2026-11-10）。

目标：保持 Go/PostgreSQL 模块化单体，让无外部认证源的实例可独立组织邀请制比赛；本地密码、队伍 token 和可选 UAAA/OIDC 共用账号、浏览器会话和授权。随后提供有界并发提交审计与管理员队伍进度视图。

## 已确认的产品边界

- 近期一位参赛者对应一个参赛账号，同一账号在一场比赛最多绑定一支队伍。
- 队伍名称独立于账号名称；新队伍统一由服务端生成不透明随机 ID，所有入口使用同一创建用例。
- 历史 user/team/Match/Assignment ID 不重写；外部数据以 `campaign_id + team_id` 对齐。
- CSV 包含队名、辅助邮箱。邮箱不作为已验证身份，不按邮箱自动合并账号或重设凭据。
- 管理员创建一次性邀请链接并自行分发；平台不发送邮件，不提供邮箱恢复。
- 激活后领取本场比赛长期 team token；数据库只保存摘要。管理员可以撤销、换发，身份和成绩不变。
- 浏览器继续使用服务端随机会话 token、HttpOnly/Secure cookie、Origin/CSRF 校验；不引入 JWT、refresh token 或外部认证服务。
- 本地管理员密码入口可独立使用；UAAA 是官方维护的可选 OIDC 入口。优先支持标准 OIDC，不把任意 OAuth 提供方视为等价身份源。
- Agent 凭据继续限定 Assignment、generation、scope、参赛关系和有效期。
- 不新增多人队伍、跨产品 SSO、自助身份合并或队列基础设施。

## 当前差距与代码落点

| 问题 | 当前落点 | 调整方向 |
| --- | --- | --- |
| 两种 cookie、两张会话表、两种浏览器主体 | `adapter/authentication/authentication.go`、`adapter/postgres/security.go`、`adapter/postgres/team_enrollment.go` | 一个账号主体、一个浏览器 session 和注销入口 |
| token 与账号绑定互斥 | `member_user_id IS NULL` 查询及 `identity.Team` 分支 | token 绑定内部账号及固定参赛范围 |
| 互斥认证模式决定会话有效性 | API/gateway 装配、`SecurityStore.WithMode` | 登录方式启用配置与既有会话资格分离 |
| HTTP adapter 编排建队、签发 token | `adapter/httpapi/admin.go`、`import_teams.go` | 事务性用例负责创建和邀请，HTTP 仅转换协议 |
| CSV 是 OIDC 学号名单 | `adapter/httpapi/import_teams.go` | 明确的队名/辅助邮箱导入，与 UAAA 邀请匹配分离 |
| ID 有账号派生、随机、调用方指定多条路径 | `app/buildcampaign/build.go` | 新建统一生成，重试靠身份唯一约束和幂等请求 |
| 登录受开赛及环境准备成败影响 | `httpapi/team_auth.go`、`campaign_join.go` | 先完成认证，资源准备保持独立生命周期 |
| 无完整错误提交记录 | `postgres/scoring_store.go` | 独立追加式提交审计，与成功奖励同事务 |
| 固定窗口和分散预算 | `httpapi/limits.go`、`auth.go` | 固定操作类别、账号/队伍预算、有界并发 |
| 管理员缺批量检查点视图 | `app/assignmentquery`、`campaignquery`、管理员页面 | 批量只读投影，复用现有奖励和进度谱系 |

以上服务端路径均相对于 `services/match/internal/`。

## 目标数据与权限模型

### 账号、登录身份与会话

复用 `users`、本地密码及 OIDC 身份记录，不把不同类型凭据强行合成一张表。OIDC 用 `issuer + subject` 唯一识别，本地密码沿用现有安全实现。

统一 session 需要保存：账号、登录方式、来源身份/凭据、创建/到期/撤销时间、不可扩大的授权范围，以及当前选择的参赛资格。

授权范围与当前选择分别建模：team token session 仅允许其绑定的比赛/队伍，不能通过 `SelectMembership` 切到另一支队伍，不能继承账号的管理员角色；账号级 session 仍需重新检查当前角色和参赛关系。API、网关、Grafana 和 Agent 凭据签发全部使用同一有效权限规则。

`identity.Service` 保留机器身份语义。移除浏览器 `identity.Team` 后，历史 Agent 凭据也必须有明确的升级处理，不能只改 cookie。

### 参赛队伍与邀请

复用 `campaign_teams`，保持账号单场唯一约束。新 ID 使用至少 128 位随机量，同一个生成器用于管理员、自助报名与批量导入。随机碰撞必须重新生成或失败，不能按“已存在 ID”复用他人队伍。外部导入编号不作为内部 ID。

邀请导入创建待激活账号、队伍和一次性邀请，并建立账号绑定。激活状态与账号审批/暂停分开；不能用 `pending` 同时表示“未审批”和“未领取”。队名创建时必填，管理员更正不改变身份并保存变更记录；首期不以名称作为幂等键或强制合并依据。

邀请保存摘要、队伍和账号关联、到期、使用及撤销信息；按队伍串行化签发/核销/重发，最多一份有效邀请。普通 GET 只显示确认页，只有明确确认 POST 才核销，避免链接预读误激活。入口页不加载第三方资源，设置 no-store/referrer-policy，令牌不进入访问日志。

建议首版邀请有效期为 24 小时且不晚于比赛关闭时间；具体值在邀请子规格中固定为配置默认值。长期 token 到比赛结束失效，不自动轮换；cookie 会话有独立寿命，不能直接继承长期 token 全部有效期。

激活事务原子核销邀请、标记激活、签发 token，并只返回一次明文。事务已提交但响应丢失时，不重放明文或重复签发，页面指向管理员重置领取流程。密码/OIDC/session/token 的明文均不进入审计与导出。

重置访问凭据须撤销旧登录 token、由它产生的 session 和相应 Agent 凭据，再生成领取邀请；不改变账号角色、队伍、Match、成绩或环境代次，也不自动终止已运行的环境。管理员账号停用与队伍凭据换发是不同操作。

### 提交、并发与审计

一次已认证、获准进入业务处理的 flag 请求分配独立 submission ID；request ID 用于网络追踪，不自动承担幂等语义。重复提交是独立尝试，目标奖励仍由现有 `(progress_root, objective_key)` 唯一约束去重。

建议新增 `flag_submissions`，保存可信提交者、凭据来源、比赛/队伍、目标环境、generation、时间、结果、目标和得分变化。外部提供的不存在/未授权目标不得通过强制外键或错误响应泄露他人信息。输入只保存有用途的带密钥摘要及版本，不保存明文。

正确、重复、普通错误及已进入业务处理的策略拒绝应可审计；成功奖励与审计同事务提交。数据库故障不能返回“已处理”。未认证、超大请求和入口限流由安全日志/计数覆盖，不无限写业务审计表。网络中断不等于事务未提交。

现有 lock order、generation 校验和发布规则保留。不同队伍并行执行；同一目标唯一奖励；提交与 reset/赛题关闭/撤销并发有明确的事务先后。读取本环境摘要应批量化，不逐个 objective 发 SQL；事务内不做外部 HTTP、环境 I/O 或导出。

固定路由类别进行限流，不用任意 URL 扩大 key 空间。限流器容量、过期、队伍速率、突发、并发、全局执行上限和数据库等待均有边界；team session 与 Agent 共享队伍预算。429 表示预算超限，503 表示全局容量不足，均说明重试退避。登录、查询、提交、重置、凭据签发、观测和导出分别设策略。

跨队 flag 识别作为后续审计增强：只在计分授权完成后于当前比赛内按摘要索引核查，结果仅管理员可见；区分当前/历史代次，不自动扣分。不能为实现红色角标扫描全库或泄露另一队身份。第一版审计和绿灰进度不依赖该增强上线。

## 交付顺序

### 里程碑一：统一认证与邀请可用闭环

拆成三个审查单元开发，作为同一个可切换版本验收，不发布半完成认证链路。

#### 1. 认证契约、数据库迁移与授权统一

主要文件：`services/match/internal/app/browserauth/`、`core/identity/principal.go`、`app/authorization/policy.go`、`adapter/authentication/authentication.go`、`adapter/postgres/security.go`、`oauth.go`、`api_credentials.go`；追加 `services/match/migrations/` 迁移并更新校验和。

- [ ] 写入独立认证子规格：字段、约束、权限矩阵、事务锁顺序、升级和切换规则。
- [ ] 用一次性 PostgreSQL 证明并发登录/撤销、范围切换与旧数据迁移的验收用例先失败。
- [ ] 统一会话端口、账号状态查询、当前角色与参赛范围交集；所有授权边界重新检查。
- [ ] API 与 gateway 共用认证结果；确认 Grafana 与 Agent 凭据签发不能越过 session 权限上限。
- [ ] 执行数据库测试和 race，保留迁移前后 ID/成绩/环境关联对照结果。

#### 2. 登录入口、配置和前端统一

主要文件：`httpapi/local_auth.go`、`oauth.go`、`team_auth.go`、`server.go`、`cmd/sysfield-match/main.go`、`cmd/sysfield-gateway/`、`apps/match/src/features/auth/`、`.env.example`、`deploy/compose.yaml`、`services/match/api/sysfield.v1.yaml`。

- [ ] 本地管理员独立可用，OIDC 按配置启用；启动校验配置完整性，UAAA 保留现有协议验证。
- [ ] 密码/OIDC/token 统一签发会话，前端按已启用入口展示，不再注销失败后切换另一套注销链路。
- [ ] 登录不因环境暂不可用失败；显式 open 才允许资源创建，仍复用现有激活用例。
- [ ] 删除 `TeamCookie`、`team_sessions` 运行读写、`SecurityStore.WithMode` 的会话过滤、team 伪用户展示及 token/成员互斥分支。
- [ ] 同步 OpenAPI、消费者测试、前端认证测试和迁移说明；原有密码账号纳入统一会话，不在此阶段删除。

#### 3. 队伍创建、CSV、邀请激活与重置领取

主要文件：`app/buildcampaign/build.go`、`app/enrollment/`、`postgres/campaign_store.go`、`team_enrollment.go`、`httpapi/admin.go`、`import_teams.go`、`campaign_join.go`、`apps/match/src/features/participants/`、`features/auth/`。

- [ ] 队伍创建、账号绑定和邀请落库由 app 用例及事务端口编排，HTTP 不再串接多个半完成写操作。
- [ ] 统一新 ID 工厂；保留原唯一成员约束及容量锁，明确同批导入的幂等键和重复请求返回值。
- [ ] CSV 预览检查队名、邮箱格式、重复行及容量；结果逐行区分新建、已处理、冲突和失败，重试不更名、不轮换有效凭据。
- [ ] CSV 邮箱不承担身份验证；OIDC 学号邀请不混入新的队伍名单导入契约。
- [ ] 激活前端显示队名和确认操作；领取 token 后可复制保存，重复激活/过期/响应丢失均有明确结果。
- [ ] 管理员展示队名、可复制 ID、辅助邮箱、激活状态；重置领取为一个操作。
- [ ] 验证同时激活/重发/撤销只有一个合法结果，数据库错误整体回滚，不改变固定席位和环境身份。

里程碑一通过标准：不配置 UAAA 可完成管理员启动、CSV 建队、分发链接、激活、token 登录、开赛前等待和凭据撤销；开启 UAAA 后仍用同一账号/会话边界，无管理员越权或身份自动合并。

### 里程碑二：有界并发、提交审计与可观测性

主要文件：`httpapi/limits.go`、`auth.go`、`submit.go`、`app/scoring/`、`postgres/scoring_store.go`、API/gateway HTTP server 装配、`deploy/nginx.conf`、`deploy/nginx/competition.conf.example`、追加审计迁移。

- [ ] 在认证与邀请公开入口上线前接入基础限流与 HTTP 超时；本阶段补完整操作分类和提交准入。
- [ ] 提交用例与 HTTP 解耦；保持 PostgreSQL 作为奖励与审计事实来源，批量读取摘要，短事务完成判定。
- [ ] 实现有容量和过期回收的速率限制器、每队与全局并发上限，所有取消/错误路径归还名额。
- [ ] 添加审计表、必要索引和分页读取接口；明确记录保留与备份范围，拒绝记录明文凭据。
- [ ] 记录延迟、429/503、准入等待、数据库连接/锁等待；高基数 user/team ID 不作为全局指标标签。
- [ ] 专项并发测试：多队、单队热点、同目标重复、reset/close/revoke 竞争、审计插入失败、超载恢复。
- [ ] 压测同时开启管理员查询和导出，报告吞吐、p95/p99、错误、连接池和锁等待；确定可部署容量后再固化默认参数。

队列扩展边界：当前同步返回最终结果。通知/统计等消费者出现时，可增加同事务 outbox；不预建队列。若未来把判定异步化，需重新定义受理 ID、查询协议和排队期间资格校验语义，不能只替换适配器。

### 里程碑三：队伍矩阵、检查点泳道与导出

主要文件：`app/assignmentquery/`、`app/campaignquery/`、新增管理员进度用例/读端口、`adapter/postgres/flag_progress.go`、`httpapi/`、`apps/match/src/features/participants/`、`features/dashboards/`、`adapter/archivedexport/tables.go`。

- [ ] 批量读取当前 Match 成员、环境、题目顺序/发布状态及计分 objectives，不按 topology 或遗留 team_id 推断归属。
- [ ] 全场分页矩阵显示队名/ID及每题完成数；展开加载单队或配对的逐题泳道，避免 N×M 请求。
- [ ] 检查点对应计分 objective，区别运行健康检查；已完成绿、未完成灰，查询失败与未分配不能显示成正常零进度。
- [ ] `progress_root` 及有效奖励决定进度；reset、restore/fresh 重导入和历史退休行为与现有计分一致。
- [ ] 当前代次和历史完成代次分别展示，不能把继承的旧奖励伪装成当前代次提交。
- [ ] Adversarial 展示固定红蓝配对，明确红席完成目标、蓝席观测权限。
- [ ] 管理员可分页查提交审计；运营导出携带格式版本、生成时间、稳定 ID 和队名快照，与归档取证导出区分。
- [ ] 在前一里程碑审计基础上增加有索引的跨队 flag 识别及红色角标；红色不覆盖有效完成状态，不自动定性作弊。
- [ ] 保留现有 design tokens、键盘可用性、窄屏滚动、加载/空/失败状态和 `useResource` 身份边界。

## 历史数据切换与发布

- [ ] 新迁移编号在实施时按分支最大编号追加，不能改写既有 SQL/校验和。
- [ ] 只读盘点用户、密码入口、OIDC 身份、无账号队伍、旧 token/session/Agent 凭据及全部历史关联。
- [ ] 无账号队伍生成内部账号并保留 team ID，不按邮箱自动合并；已有账号绑定保持不变。
- [ ] 对无账号队伍所属的历史参赛关系完整处理，不能只迁移 open 比赛；不改变已归档业务状态。
- [ ] 切换时旧浏览器会话失效；旧 team token 和队伍主体 Agent 凭据撤销，管理员通过新邀请重新分发。已绑定账号的密码/OIDC 可重新登录。
- [ ] 不迁移明文秘密；历史凭据表可以保留为只读历史数据，但运行代码只走新链路。
- [ ] 邀请、登录来源、提交审计加入适用备份/导出范围；归档不得包含有效秘密或可用于登录的凭据摘要。
- [ ] 维护窗口先离线备份，在一次性数据库试迁移和恢复；应用、gateway、前端同版本切换。
- [ ] 不在活跃比赛中直接升级认证；回滚使用匹配版本和完整恢复方案，不删除迁移/journal 行。

## 验证要求

先执行受影响行为的失败用例，再实现并修复。每个审查单元提供问题、最终行为、验证结果和限制。

```sh
make build
make check
make test-unit
make test-db
python3 -m pytest tests/python tests/e2e/unit -q
pnpm --filter @sysfield/match test:browser
```

并发实现增加受影响包 `go test -race`，不能以跳过 PostgreSQL 测试代替数据库验证。独立压测使用明确归属的一次性数据库及实例。真实 Sysbox/WireGuard/Tetragon 验收只在空闲隔离宿主串行执行，显式验证镜像和至少两个资源 worker，不借用生产实例。

## 下一步执行范围

先完成里程碑一的认证子规格、迁移设计和权限测试矩阵，再实施三个审查单元。里程碑二、三分别编写以最终接口为基线的详细实施计划，不在当前总计划中提前固定所有函数签名或创建空壳模块。

这份计划只登记目标与交付边界；现行行为仍以 [比赛模型](../../competition.md)、[架构](../../architecture.md) 和正式 OpenAPI 为准。
