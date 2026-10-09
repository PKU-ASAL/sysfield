# 红蓝比赛模型实施前架构审查

日期：2026-10-09。审查基线：业务代码 `49971e0`；设计提交 `0bd42db`，计划提交 `8517a92`。
本次是源码、契约与定向测试审查，不是生产数据审计或新功能验收。

设计原则见[比赛模型](2026-10-09-competition-modes-and-observation.md)，执行顺序见
[阶段计划](../superpowers/plans/2026-10-09-competition-modes-reset-vm-observation.md)。

## 后续前提修订

用户确认没有生产比赛，采用清洁切换，不要求保留旧测试比赛的在线身份与数据。
下面源码风险依然说明直接替换正在运行实例为何不安全；处理方式改为让旧实例用原版本
完成清理并退出，新模型使用新测试状态，而不是构建 backfill、旧 flag 派生器或双轨兼容。
保留 Sysbox 赛题合同，删除已被替代的控制面字段、入口和配置。以当前设计第 12 节及阶段
计划的清洁重构约束为准；原审查中关于跨版本数据保留的建议不再作为实施要求。

## 结论

保留 core → app → adapter 的模块化单体、持久资源 journal、单一观测归档提交者。
Match 是业务关系和授权边界，不能成为第二套资源执行器。当前主要差距是
`assignment.team_id` 同时承担环境归属、互斥范围、凭据归属、计分主体和拓扑命名输入。
新增模式字段和放宽同队检查无法安全实现共享环境。

以下优先级描述新功能启用前的阻塞程度，不表示当前单队模式都存在对应漏洞。

## 发现及落地要求

| 优先级 | 代码依据 | 风险与要求 |
| --- | --- | --- |
| P1 | `internal/app/authorization/policy.go`、`internal/core/identity/principal.go`、`internal/adapter/httpapi/auth.go` | 目前主要按同队和 generation 授权，没有 Match/Seat。增加从可信存储解析的席位上下文；Scope 只能缩小能力，不能绕过红蓝政策。覆盖 browser、Team token、Service token 三类入口。 |
| P1 | `internal/adapter/postgres/scoring_store.go` 的 `Submit`、`Award` | Submit 用环境 team_id 发分；Award 接受传入 team_id。所有发分入口统一验证收款红席位，不能只改 HTTP 提交。Progress、榜单和管理员 verify-flag 同步更新语义。现有唯一约束已防止重复 award，不能把响应重复分值误报为数据库重复计分。 |
| P1 | `internal/app/activate/service.go`、`internal/adapter/postgres/activation_store.go` | 当前切题自动 suspend 同队其他环境并撤销接入。共享对局必须同时考虑两席位的活动槽；蓝队只切换查看页面不能触发激活/销毁。Adversarial 首版由管理员推进共享环境，不允许红蓝各自调用原切题接口改变对方环境。 |
| P1 | `internal/app/coordination/resources.go`、`assignments.go`、`internal/adapter/postgres/lifecycle_locks.go` | 当前互斥为 campaign/team。共享环境要求同 Match 请求互斥、两队活动槽不冲突、archive 对所有工作排他。不能分别获取红/蓝锁后互相嵌套；继续使用唯一的非重入协调入口。数据库锁顺序还须包括现有 subnet 全局锁，不能直接套用原计划的 campaign→match→seat→assignment。 |
| P1 | `internal/core/campaign/assignment.go`、`internal/adapter/postgres/observations.go` | 拓扑名包含 team，归档登记通过可信字段重新推导。变更 team 字段含义会让旧资源、journal 与归档失联。保存旧拓扑运行命名身份；新 Assignment 使用固定运行命名身份，业务权限不从名字反推。旧 assignment ID、canary、topology、journal payload/digest 均不得重算。 |
| P1 | `internal/app/reset/reset.go`、`internal/adapter/postgres/assignment_store.go:333` | Reset 在撤销之后推进 generation，尚无持久 reset request/fence/同事务事件，旧成功资源通常保留。自助 reset 前补可恢复意图、清理与代次目录。当前 CommitReset 拒绝 archived/discarded，但没有玩家 open 窗口、额度、幂等规则，不能直接向选手开放。 |
| P1 | `cmd/cyberfield-gateway/handler.go`、`export.go` | 网关重用 EnvironmentRead，并推导当前 topology。仅改后端 API 会留下另一套权限。共享 app 授权/代次解析合同，网关只处理传输；保留逐页/逐块重新鉴权、签名和固定快照。 |
| P2 | `internal/app/buildcampaign/build.go`、`internal/adapter/postgres/campaign_store.go` | 现有比赛先 commit 再动态 AddTeam；“committed 后禁止一切席位新增”会破坏现有报名。冻结模式、政策和已有配对；新增报名不得改既有配对，新 Match 必须完整校验并原子定稿后才有资源/凭据资格。 |
| P2 | `internal/app/credentials`、`internal/app/access`、`internal/adapter/httpapi/package.go` | 目前没有独立红蓝接入凭据合同。必须区分调用者团队与目标环境；租约和 package 缓存按席位/能力/generation 隔离，撤销作用于整个目标 generation。只读蓝队不能领原攻击 package。 |
| P2 | `web/src/features/contestant`、`web/src/features/environments` | 当前页面以队伍环境为中心。引入我的对局/席位/代次选择；保留 useResource 身份边界，拒绝旧请求覆盖新选择。按钮隐藏不是权限实现。 |
| P2 | `internal/adapter/observationsource`、`observationarchive`、`tests/architecture/boundaries_test.go` | 当前唯一 writer 嵌入 Tetragon。VM receiver 调用相同 Go 包并不能保证单 writer，须明确进程级唯一写入入口与 commit ACK。sensor 嵌入包不能导入 app；接收适配器不能在另一个进程自行打开 manifest 写入。 |

## 对原计划的修正

1. 不先上线跨队鉴权再改计分。可分别审查 PR，但 Match、授权、计分与接入在完整验收前
   不启用 adversarial/观察蓝；发布时一次切到新模型，不保留旧执行器或模式 fallback。
2. 增加共享协调、活动槽和稳定运行身份工作包；关系 migration 本身不能算 M1 完成。
3. 先建立真实 generation 目录和历史查询，再开放玩家 reset。旧游标有历史权限时继续
   指向旧代；需要拒绝的是错代、越权和无效签名，而不是 reset 后一律拒绝旧游标。
4. 用户后续确认每代轮换且仅接受当前代 flag：首版增加 FlagInstance 与派生版本；
   保留稳定 Objective 和跨 generation 的获奖唯一性，不增加轮次计分引擎。旧测试实例原版清理退出，新实例从首代用新派生；提交与切代必须同锁序串行化。
5. writeup 与历史观测分开 PR；首版不做自动评分，载体细则在对应实施任务中确定。
6. VM 先只读核查制品，再单 VM 本地采集，最后认证交付。现有 SysArmor 已部署与可靠
   ACK 均不是已验证事实；真实 VM 制品不可用时记录阻塞，不用 mock 宣称闭环通过。
7. 不将 Participation 单独建表作为前置：先复用 campaign_teams 的报名关系，避免维护
   两套资格事实。跨比赛 Team 身份标准化可另做，不强行塞进这次迁移。

## 目录与职责

- `internal/core/campaign`：先容纳 Mode、Match、Seat 和纯校验，沿用现有 campaign 聚合语言。
- `internal/app/matches`：配对配置和定稿用例；通过窄 ports 访问持久层。
- `internal/app/authorization`：集中席位能力策略；资源上下文由可信 repository 提供。
- `internal/app/coordination`：扩展现有协调机制，保持公平、取消清理、campaign 排他和非重入。
- `internal/app/scoring`、`reset`、`access`：扩展已有用例，不创建第二套同名引擎。
- `internal/app/observationquery`：可信代次选择与读取目标合同；HTTP 和 gateway 共用。
- `internal/adapter/postgres`：事务、外键、唯一约束、回填、锁顺序；新表按职责拆文件。
- `internal/adapter/httpapi` 及新的 gateway adapter：传输、DTO、分页；`cmd` 仅保留装配。
- `web/src/features/matches`：对局与席位界面，复用现有客户端和请求身份隔离。

上述新增路径是实施目标，不是当前已存在的模块；共享 app 合同需同步架构测试的显式允许列表。
AGENTS.md 当前执行不变量保持有效；每个行为 PR 同步更新相关规则，不能提前把 VM 单 writer
切换或历史授权描述成已经上线。

## 验证证据和限制

本次执行并通过：

```sh
go test ./tests/architecture ./tests/contract ./internal/core/... ./internal/app/authorization ./internal/app/reset ./internal/app/scoring
```

`internal/app/scoring` 当前无测试文件；真实评分测试位于 PostgreSQL adapter，不能以上述
命令代替。此次未运行数据库迁移、生产恢复、浏览器或 Docker/VM E2E；没有修改生产状态。
正式实现必须补真实数据库配对/计分/reset 交错测试、迁移前后总分与身份比对、红蓝权限
矩阵以及源端故障验证。文档审查不能证明无潜在缺陷。
