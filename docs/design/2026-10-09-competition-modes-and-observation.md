# 比赛模式、对局、重置与统一观测设计

日期：2026-10-09。状态：历史设计基线。当前实现以 [架构](../architecture.md)、[运行指南](../operations.md) 和 OpenAPI 为准；本文保留决策背景，不代表当前待办清单。

本文记录已确认原则及建议采用的首版默认行为。它取代
[前期红蓝重置与 VM 调研](2026-10-08-red-blue-reset-vm-observation-review.md)
中的“Offensive 不包含蓝队”和“蓝队拥有环境”模型假设；该文的源码调查仅作为
历史依据。实际部署以架构、运行指南和验收记录为准。

## 1. 目标与范围

统一表达两种模式，不维护两套比赛引擎：

- **offensive**：一个红队进行渗透，可选一个蓝队读取遥测并溯源。蓝队不能干预题目环境。
- **adversarial**：一个红队与一个蓝队一对一，共享一套题目环境。蓝队在日志溯源之外，
  可按明确规则执行防守操作。

代码、API 和数据库统一使用 `adversarial`，不再并列引入 `adversal`。
角色与模式不同：蓝队可以存在于两种模式，区别是它是否有环境干预能力。
“只读蓝队”可以向平台提交 writeup，但不能对题目环境执行写操作。

首版保持 Go 模块化单体、PostgreSQL、现有持久资源协调和观测归档链路。不增加消息总线、
通用规则引擎、独立评分服务或一套 VM 专属蓝队平台。CI 建设单独安排。
蓝队暂以 writeup 交付成果，不设计结构化溯源答案、自动评分、检测信号到得分的转换，
也不引入蓝队专用 submission 状态机。

### 测试重构前提（2026-10-09 更新）

用户确认当前没有生产比赛，本轮不承担旧测试比赛数据的在线兼容或无停机升级。
采用清洁切换：保留赛题 bundle 与 Sysbox 发布合同，在新数据库/独立测试实例中建立新模型，
旧测试运行环境确认完成清理后退出。默认不回填旧比赛、历史分数、凭据和归档到新模型，
必要的旧证据可离线保存；这不授权删除未识别或仍在使用的 VM、实例和数据。

不新增旧 flag 派生器、team-owned 授权 fallback、双写、旧 API 别名或执行模式开关。
新环境从首个 generation 起使用逐代 flag 协议。分 PR 开发不要求旧二进制兼容新 schema，
但最终切换必须清除替代掉的字段、接口、配置和测试。已发布 SQL/checksum 仍不可改写；
追加迁移可删除废弃结构，不以“append-only”作为保留旧业务字段的理由。

所有赛题经 Sysbox 执行，赛题 bundle 与 runtime revision 是复用边界；不为 Docker/VM
另造比赛引擎。平台归属、敏感输入、网络接入和遥测身份仍需实际集成验证，使用同一
Sysbox 不等于这些控制面合同已经自动兼容。

## 2. 当前实现与目标之间的差异

| 当前事实 | 实施所需变化 |
| --- | --- |
| Assignment 主要以 team_id 归属环境，权限按同队判断 | 以 Match 归属环境，以席位推导权限和获奖队伍 |
| flag 提交将分数记给 assignment.team_id | 记录经过鉴权的红队席位；不能直接放宽跨队检查 |
| reset 保留 assignment，推进 generation，不更换 flag | 保留 assignment 身份，每代轮换 flag 且仅接受当前代；补持久重置审计 |
| reset 当前是管理员接口 | offensive 可受控自助；adversarial 走请求审批 |
| 已有 score_awards 防重，但只按 assignment/scoring_key | 明确红队席位和目标，generation 不进入得分唯一性 |
| 旧 generation 观测引用可保留，查询/导出默认当前 generation | 增加可信代次目录和历史读取授权；游标固定到被选代次 |
| Docker Tetragon 链路已部署；VM SysArmor 状态未充分核实 | 先核验一台 VM，再增加受控来源接入，不假定 guest 已有遥测 |

主要源码锚点：`internal/core/canary/canary.go`、
`internal/adapter/postgres/scoring_store.go`、`assignment_store.go`、`observations.go`、
`internal/app/reset`、`internal/app/authorization`、`cmd/cyberfield-gateway`。
迁移前应重新核对实际代码，不把旧注释中的取证策略当作当前执行保证。

## 3. 统一领域模型

```mermaid
erDiagram
    CAMPAIGN ||--o{ PARTICIPATION : enrolls
    TEAM ||--o{ PARTICIPATION : joins
    CAMPAIGN ||--o{ MATCH : contains
    MATCH ||--|{ MATCH_SEAT : assigns
    PARTICIPATION ||--o{ MATCH_SEAT : occupies
    MATCH ||--|| ASSIGNMENT : owns
    ASSIGNMENT ||--o{ RUNTIME_GENERATION : runs
    MATCH_SEAT ||--o{ SCORE_AWARD : earns
    RUNTIME_GENERATION ||--o{ OBSERVATION_SOURCE : identifies
```

图中的 Match—Assignment 一对一是首版约束。一个比赛可有多个对局，队伍按配置推进到下一题。
未来确有“同一对局多题”需求再放开该关系，计分键仍保留 assignment 维度。

| 对象 | 职责与稳定性 |
| --- | --- |
| Campaign | 模式、时间窗口、冻结后的题目配置及政策；沿用 draft→committed→open→closed→archived |
| Team | 稳定队伍身份，不携带永久红/蓝属性 |
| Participation | 队伍报名某场比赛及资格状态 |
| Match | 固定配对及其题目目标；不是新的资源执行器或完整淘汰赛引擎 |
| MatchSeat | participation 在该对局的 red 或 blue 席位；能力由模式和政策决定 |
| Assignment | 对局拥有的逻辑题目环境，绑定不可变 scenario revision；reset 不换 ID |
| RuntimeGeneration | 一次运行的资源、网络、来源身份和历史证据边界；reset 才推进 |
| Objective | 赛题中稳定的红队计分目标，如 flag key；与运行代次无关 |
| ScoreAward | 不可被 reset 清除的获奖事实，收款主体是席位对应的队伍 |
| ObservationSource | generation 下的 node、来源类型和可信采集身份 |

数据库与应用共同维护以下约束：

1. 每个 Match 恰好一个 red；offensive 可以没有 blue，adversarial 必须一个 blue。
2. 同一 Team 不能同时占据一个 Match 的两个席位；席位参与者属于同一 Campaign。
3. 首版同一队伍同一比赛最多有一个正在开放的对局；“正在开放”资格由事务内协调保证，
   不能只由前端控制。历史已结束对局不占这个槽位。
4. 比赛模式与政策在 committed 后冻结，已有对局席位在配对定稿后冻结。沿用动态报名时，
   新增队伍只能建立新的、完整校验后原子定稿的对局，不能修改已有配对。替换、弃权等特殊处理走显式管理操作与审计，
   不能修改正在进行的配对来转移已有分数或日志权限。
5. 环境属于 Match，既不属于蓝队，也不属于红队。攻击和防守接入是两份独立授权。
6. 先由现有 assignment 状态投影对局的待开始、运行、结束状态；不要新增一份可与
   campaign/assignment 冲突的独立资源状态机。

## 4. 两种模式与集中能力预设

采用“固定两种模式＋集中权限策略”，不做任意权限编辑器。判断输入为：

`principal + campaign participation + match seat + mode + campaign state + target assignment/generation`

通过服务端可信数据解析，不接受调用者提交的得分队伍、topology、节点路径作为授权依据。
前端显示可以隐藏按钮，但每个 HTTP 请求、异步任务和续页都必须重新检查权限。

| 能力 | 红队（两模式） | Offensive 蓝队 | Adversarial 蓝队 | 管理员 |
| --- | --- | --- | --- | --- |
| 查看脱敏题目信息 | 是 | 是 | 是 | 是 |
| 获取攻击入口与攻击接入 | 仅本对局目标 | 否 | 否，以防守接入代替 | 按管理权限 |
| 提交 flag | 是，奖励本红队 | 否 | 否 | 单独裁定权限，不冒充选手 |
| 当前与历史遥测、导出 | 默认否 | 本对局内允许 | 本对局内允许 | 明确授权 |
| 提交自己的 writeup | 非本期蓝队交付范围 | 是 | 是 | 管理/下载权限 |
| VM/容器命令、修补、服务重启 | 平台不默认发管理凭据，攻击行为受赛规约束 | 否 | 必须在政策允许的操作范围内 | 是 |
| Offensive 直接 reset | 可按额度/冷却允许 | 否 | 不适用 | 是 |
| Adversarial reset | 可申请，不自动批准 | 不适用 | 可申请，不自动批准 | 审批/执行 |
| 配置比赛、改配对、改分 | 否 | 否 | 否 | 对应管理权限和审计 |

建议动作名：`match:read`、`attack:access`、`flag:submit`、`observations:read`、
`observations:history:read`、`observations:export`、`environment:defend`、
`environment:reset:request`、`environment:reset:execute`。具体权限常量可按已有风格命名，
不得把“攻击访问”实现为放宽 `EnvironmentRead`，否则会泄露遥测或内部管理信息。

防守操作与整套环境重置严格分开。adversarial 表示可参与防守，不表示可以获取宿主 Docker、
Sysbox API、平台密钥或无限次重建环境。首版先集中定义允许的防守入口，不建设通用远程运维平台。

## 5. 红队计分与 flag

### 5.1 首版动态 flag 实例与稳定计分目标

当前实现是动态派生、运行时注入：flag 明文不落库，由 master key、assignment ID 和 flag key 派生后注入运行环境；同一 assignment 的不同 generation 目前得到相同 flag。

2026-10-09 用户确认调整：每次推进 generation 都轮换 flag，仅接受当前代 flag。
重置前已取得但未提交的旧 flag，在代次切换后失效，无宽限期；已获分数保留。
轮换不产生新的计分机会。新派生协议以带版本、域分隔和无歧义编码的
`assignmentID + generation + flagName` 为 HMAC 输入。相同代次的重复 Apply、重启或
回执丢失恢复必须复现相同值，不能重新随机生成。

增加 FlagInstance：唯一身份为 `(assignment_id, generation, objective_key)`，记录
派生版本与 digest，不存明文；目标仍由不可变 revision 的 flag key 表达。
实例创建与 generation 推进在同一事务提交。是否可受理由当前可信 generation、
比赛窗口及席位资格共同决定，不维护可与当前 generation 冲突的第二个 active 指针。

提交与代次切换必须通过相同的数据库锁顺序串行化：提交先获得锁并成功提交，则保留
旧代首次得分；代次切换先提交，则旧 flag 返回 `incorrect`、增量 0。判断以数据库
事务为准，不以 HTTP 到达时间、客户端声称的 generation 或内存预检查为准。
ResetRequest 的申请、审批或 pending fence 本身不推进 generation，也不提前失效旧值；
在代次切换事务提交前仍按旧当前代校验，提交后不再恢复旧代受理资格，即使新环境创建失败。
新实例值必须校验通过后才判断是否已得分，不能让旧值因已有 award 返回成功语义。
历史日志的读取权不赋予历史 flag 的提交权。

唯一得分键为 `(campaign_id, match_id, red_seat_id, assignment_id, objective_key)`，
其中 generation 不参与。可简化物理索引中的冗余字段，但必须具备同等唯一性与外键约束。
同一红队提交同一目标多次，最多一个 award；重复提交回复 `already_solved`，本次
`score_delta=0`，先前获奖分数用不同字段表示。Scoreboard 按 award 汇总，不能统计
提交事件数量来计分。

每次提交在事务中检查比赛窗口、当前红队席位、目标所属 Match、当前 generation 的 FlagInstance 和 flag digest，
获奖主体从席位解析。不能把当前 assignment.team_id 直接视为收分者。
并发提交、reset 与提交交错由锁顺序和数据库唯一约束保证。错误或重复提交可保留审计，
但不新发分。裁判纠错使用单独调整记录，不覆盖原获奖事实。

### 5.2 明确暂不做的计分功能

- 不按 reset 次数重新给分，不通过 generation 隐式创建新一轮。
- 首版实现按 generation 轮换 flag，但不做周期得分或蓝队自动评分，也不引入 Round/score epoch。
- 不预设红蓝是零和计分；未来蓝队溯源、防守、可用性分项另定规则。
- flag 防重不能证明独立攻破或杜绝队伍串通，比赛纪律与证据审查另行定义。

## 6. 蓝队 writeup：最小交付边界

首版蓝队成果只作为所属 Match 的 writeup 接收。可用平台受控上传入口；已有交付系统能
满足需求时可先复用，不为它设计问卷、攻击图答案 schema、机器评分或一套新 submission 引擎。

仅确定必要合同：提交者必须是本对局蓝队；归属 campaign/match/blue seat；记录提交时间；
保留提交件身份或版本以便区分修订；由提交队伍和有权限的裁判查看。其他红蓝队默认无权读取。
内容可引用 generation、节点和事件 ID，但首版不解析或校验 writeup 的推理结论。
reset 不删除 writeup；其内容引用旧代证据也应继续可查。

载体（Markdown/PDF/压缩包）、文件大小、修订次数和人工评阅流程在实现上传入口时确定，
不是本轮比赛模型和 VM 接入的阻塞依赖。若采用文件上传，必须有大小限制、私有存储、
安全下载和禁止服务端执行/自动解压的基础保护。首版不提供公开互评，也不自动暴露红队答案。

## 7. 比赛时间和遥测开放

首版默认蓝队在 open 窗口内实时读取本对局遥测，closed 后可在保留期内复盘和导出。
writeup 截止时间单独配置，默认比赛结束；如果需要赛后提交，必须明确写出时间而不是
靠环境继续运行延长提交权。资源归档不会自动撤销已授权历史证据访问。

将来需要赛后盲测或延迟公开日志时，增加观测开放时间/阶段政策即可，不增加第三种模式。
一期不实现多阶段竞技调度器。

遥测可能含命令行中的 flag、凭据和初始化细节。默认禁止红队通过平台读遥测，平台自身
部署密钥必须不进入可读事件。题目内凭据是否向蓝队可见由赛规明确；不能笼统脱敏到无法
溯源，也不能把平台凭据当题目证据暴露。遥测交付通道不能变成蓝队反向控制环境的通道。

## 8. 重置政策与持久执行

### 8.1 政策预设

| 模式 | 普通发起方式 | 决策 | 不变量 |
| --- | --- | --- | --- |
| offensive | 红队自助；是否启用由比赛配置决定 | 事务内校验冷却、次数、状态 | 蓝队不能干预；通知蓝队新代次 |
| adversarial | 红蓝双方都可提出申请 | 管理员审批，或未来明确的故障判据 | 任一方不能单方面抹掉对方进度 |

承诺的首版机制是幂等、冷却/额度、审计和可恢复执行；具体次数和间隔由运营配置并在
committed 前冻结，不在代码中把某个随意数字当通用赛规。未配置自助政策时拒绝自助，
不要隐式“无限次允许”。同一环境只允许一个进行中的 reset。

ResetRequest 记录 request ID、幂等键、发起席位、原因、审批身份、状态、前后 generation
及失败原因。审批是比赛业务决策，不复用 Sysbox 资源动作作为审批记录。接口返回202只代表
已受理，客户端必须显示进行中并查询结果，不能直接展示“重置成功”。

### 8.2 安全顺序

1. 事务内校验资格、时间、额度与幂等，持久化 reset intent 和审计。建立 pending fence，
   阻止协调器依据旧 desired state 重建旧代。重复请求返回同一操作。
2. 使用已有持久访问撤销机制吊销本环境双方旧代 lease/package，确认 peer 注销；
   不影响其他对局，不提前释放未确认地址。
3. 限时收尾观测并记录最后可信提交水位、来源状态和未确认缺口。VM/采集器已死时明确
   标记未知，不能无限等待或假称无损排空。
4. 通过现有 durable journal 清理旧资源。历史归档和得分保留；如需取证快照，必须是
   显式有期限/容量的策略，不默认永久保留仍运行的旧环境。
5. 在同一事务推进运行代次、登记新 FlagInstance 和审计事件，旧 flag 从该提交点失效；
   创建新资源及来源身份；资源和必要遥测就绪后，为双方分别签发
   当前权限允许的新接入。每一步失败均可恢复，不能通过删除 journal 强行重来。

reset 恢复的是不可变题目基线，可能抹掉蓝队修补，界面应明确提醒。不得自动清除 SLA
停机证据、扩大比赛窗口或创建新的计分轮次。若允许维修期 SLA 豁免，必须显式审批且限时。

## 9. 历史遥测、分页与导出

蓝队操作入口统一为“我的对局→题目环境→代次→事件查询/导出”。用户无需根据 Docker/VM
更换工具。拟扩展以下合同，具体 OpenAPI 与消费测试随实现提交：

- `GET /v1/assignments/{id}/observations/generations`：可信历史代次及采集状态。
- 现有 `/observations/stream` 增加 `generation` 选择，缺省初次请求选择当前代次。
- 现有 `/observations/export` 同样按明确 generation 导出固定 committed 快照。

必须从可信 generation 记录或有完整保留保证的投影中核验代次存在，不能只允许任何
`generation <= current`。返回代次起止、重置原因、节点/来源覆盖、最后提交时间和缺口，
不要把拓扑名或宿主路径当客户端权限标识。

首次读取选定代次后，游标固定到该代次；reset 不把旧游标悄悄指向新环境。有历史权限的蓝队
可以继续读取旧代快照；generation 绑定的运行凭据不能自动继承历史权限。每页重新鉴权，
红队读取当前/历史日志均拒绝。源端迟到 G0 事件只能写入 G0，不能混入 G1。

沿用现有 Loki 有界分页用于交互查询，canonical archive 分块导出用于完整证据。
没有事件、索引滞后、采集器失联、因重置结束和历史已封存是不同状态。归档存在不代表
采集无丢失；缺少 checkpoint 的导出不能报告成功。现有同时间戳组限制、游标重启失效、
未支持的历史格式保持显式，不能用新模式掩盖这些边界。

## 10. Docker 与 VM/SysArmor 对齐

### 10.1 已知事实与先决验证

当前 Docker 观测采用固定 Tetragon，在 archive listener 入队前排除确认无关身份，
落盘前继续精确归属核验。已有查询、分页、导出和告警可复用。

VM 方面尚未证明实际 L3 guest 已安装、运行并接入 SysArmor。题目引用 rootfs 不等于
实际生产挂载已有制品；sysbox-init ping 不等于 SysArmor 就绪。先在一个新建的隔离 VM
核对实际 kernel/rootfs hash、agent 安装路径与版本、服务状态、BPF/BTF 能力、本地事件及序列。
不停止或复用用户正在使用的两台 QEMU 测试机。

### 10.2 最小接入路径

```mermaid
flowchart LR
    D[Docker 宿主 Tetragon] --> W[统一且唯一的归档提交入口]
    V[VM 内 SysArmor] --> R[窄遥测接收适配器]
    R --> W
    W --> L[Loki 查询索引]
    W --> E[固定快照导出]
    L --> G[同一蓝队授权网关]
    E --> G
```

复用 SysArmor 现有 CanonicalEvent、本地 spool 和 DataBatch/DataAck 协议，不新造采集器，
不引入完整 Manager/Kafka 平台。当前 standalone 本地存储与 managed enrollment 的远程
交付接线不同，必须确认断线补传实际可用；如缺功能，在 SysArmor 补窄的交付绑定。
本地 watch/get 会截取最近记录的路径不能当成可靠批次搬运协议。

优先复用受限管理路径上的现有 TLS gRPC；如果 VM 无合适管理路径，再明确实现并验证
vsock 传输适配，不能把已有管理 vsock 当成已经提供持久遥测 ACK。运行时只允许 guest
到接收端的必要流量，不能绕开题目防火墙建立跨队访问通道。

接收凭据绑定可信 Match/Assignment/Generation/Node/VM 实例；guest 的标签不能自行决定
归属。保留来源 event ID、sequence、enrollment epoch、boot ID 和原始 schema。boot、
enrollment 与进程序列生命周期分别定义，不能假定普通重启一定重新注册或序列一定归零。
重置后新实例使用新身份；从 rootfs 克隆时不能复制已注册身份和传输游标。

统一蓝队访问合同，不伪造完全相同的原始事件。共同展示事件时间/接收时间、进程、行为、
节点、generation 和 source；保留 SysArmor 原文及 raw_ref，对无法映射的字段明确缺失。
VM monotonic time 只能在同一 boot 内解释。SysArmor 检测信号与原始事件分开，不自动触发得分。

当前规范要求 Tetragon 为唯一 canonical writer。接 VM 时必须显式调整这个写入边界，
让接收适配器调用同一个权威提交入口，不能另开进程并发写同一 manifest，也不创建一套
独立 VM 历史归档。只在归档持久提交后 ACK，并验证 commit 后 ACK 前崩溃、重复 batch、
部分批次失败和 spool 回收的交错。协议含字段不代表这些保证已实现。

Guest root 被攻陷时可能停用或伪造遥测；通道认证证明来源，不证明失陷来宾的诚实性。
展示 agent 失联和缺口，保留宿主生命周期/网络证据作独立参照；不把 guest 自报日志作为
唯一评分事实。本期不承诺 kernel/precommit 队列故障下零丢失。

## 11. 代码与存储边界

| 位置 | 实施责任 |
| --- | --- |
| `internal/core/` | 模式、席位、稳定目标、reset 资格等纯规则 |
| `internal/app/` | 对局配置、授权策略、评分、重置请求、历史观测用例和窄 ports |
| `internal/adapter/postgres/` | 关系约束、award 防重、reset 幂等与同事务事件、generation 目录 |
| `internal/adapter/httpapi/` 与 gateway | 参数校验、鉴权入口、DTO、游标与响应，业务政策不散落在 handler |
| `internal/adapter/observationsource/` 与接收适配器 | 源身份核验及受控接收；不决定得分或对局规则 |
| `internal/adapter/observationexportarchive/` | 只读归档快照与分段位置，不反向依赖运行容器 |
| `cmd/` | 依赖组装、配置与生命周期管理 |
| `web/src/features/` | 按席位能力显示入口、reset 状态、代次日志及 writeup 交付入口 |
| `api/`、`tests/` | 双向路由契约、授权矩阵、真实 Docker/VM 证据 |

Sysbox 仍负责资源执行、可信运行时身份与生命周期；SysArmor 负责 guest 采集、规则和已有
交付能力；CyberField 负责比赛关系、权限、计分和证据归属。不要让 Sysbox 认识比赛分数，
也不要让 SysArmor 通过 guest 标签自行决定蓝队归属。

建议新增窄的 matches/match_seats、generation history、reset requests 等持久数据；确切 DDL
按实施阶段提交。所有迁移 append-only，不改已发布 checksum。基础约束包括席位唯一、
成员同场比赛、计分唯一和重置幂等，不依赖 UI 隐藏按钮保证。

## 12. 清洁切换与旧实现退出

1. 保存源码、赛题 bundle 和需要保留的测试证据；列出待退出实例与资源所有权。
2. 在空数据库和独立标记的测试栈应用追加迁移，直接建立 Match/Seat/FlagInstance 模型。
   不构建旧比赛在线回填器，不移植旧 journal、token、package 或 Loki 游标。
3. 通过正式用例重新发布/登记 Sysbox 赛题 revision，创建新测试比赛；新实例从第一代
   使用 generation-bound flag。不需要旧派生器或双版本校验入口。
4. 旧实例仍用其原版本和完整 journal 完成撤销、资源清理，确认权属库存为空后退出。
   不把运行中的旧操作搬入新模型，不靠删除 journal 假装资源已释放。
5. 原子切换测试访问入口到完整的新版本。旧 team-owned 授权、旧派生函数、废弃字段、
   路由、DTO、配置和测试在替代 PR 或最终收口 PR 中删除，不能以“以后兼容”为由保留。
6. 失败时重新创建隔离测试实例或整体还原对应版本的离线快照，不让旧二进制读取新 schema。
   新模型内部的重启恢复、reset 历史、分数防重和真实故障演练仍为必需验收。

## 13. 并行实施分期与验收门槛

实施前代码审查补充见[审查记录](2026-10-09-competition-implementation-review.md)。
执行顺序以[修订阶段计划](../superpowers/plans/2026-10-09-competition-modes-reset-vm-observation.md)
为准：先共享运行身份/协调，再权限与评分，先历史代次再开放自助 reset。
下表 M/V 编号是工作包标识，不表示必须按编号串行。

共同前置：先冻结 Match/Seat/Assignment/Generation 词汇、权限矩阵和红队固定目标计分语义。
两路可并行，但不能分别发明相互矛盾的 generation 或 source 身份规则。

| 批次 | 交付 | 前置及验收 |
| --- | --- | --- |
| M1 | 模式、对局和席位；清洁数据库初始化 | 新建比赛及关系与并发约束真实 DB 验证 |
| M2 | 集中授权、接入分离、红队评分归属 | 红跨错目标、蓝提交 flag、红读日志均拒绝；重复并发只发一份分 |
| M3 | 两模式 reset 政策、幂等和审计 | 冷却/额度竞争只消耗一次；中断恢复；旧代接入失效；分数不变 |
| M4 | 蓝队当前/历史代次查询与导出 | G0/G1 不串代；reset 后旧证据可查；每页/块重鉴权 |
| W1 | 最小 writeup 交付 | 权限与归属正确；内容形式和评分不阻塞 M/V；不自动判分 |
| V0 | 实际 VM/SysArmor 审计 | 已装/已跑/已采/已接入四项分别给证据，不碰活跃用户测试机 |
| V1 | 单 VM 本地 SysArmor 采集 | exec/exit/connect 标记真实产生；版本、内核能力与开销明确 |
| V2 | 认证批次交付、同一归档提交入口 | 断连重传、ACK 丢失、接收器重启、批次去重真实验证 |
| V3 | VM 经相同蓝队查询/导出及重置联合验收 | 实际权限、历史代次、旧身份隔离；通过后扩到 L3 多节点 |

M1–M4 与 V0–V1 可以并行；V2 使用共同来源合同，V3 依赖 M2/M4。每批独立 PR，共享文件单一
负责人，先合并依赖再 rebase。数据面真实 E2E 在同一宿主串行执行，使用已识别的隔离栈。

最低验收矩阵：

- offensive 无蓝、有观察蓝两种配置；adversarial 一红一蓝；非法同队/缺席位拒绝。
- 蓝队只读模式不能获取管理接入或调用防守/reset 执行；仅能提交自己 writeup。
- 红队只能攻击和提交本 Match 目标；不能读取蓝队日志、writeup、历史导出或管理凭据。
- 红队已得分→reset→提交新 flag：already_solved、score_delta=0；提交旧 flag：incorrect、增量 0。
- 未得分→reset→旧 flag 拒绝、新 flag 可首次得分；重复 Apply 值不变，跨 generation 值不同。
- 两种提交/reset 锁交错、切换事务回滚、新代创建失败、同一新协议下前代 journal 恢复均按上述边界验证。
- 并发提交与 reset 两种先后次序、防重、席位撤销、比赛关窗与重复幂等请求真实 DB 验证。
- reset 在撤销、清理、创建和观测就绪阶段中断可恢复，不复活旧 peer，不改他人资源。
- 旧 generation 日志保留且可读，新日志正确归属；已有历史游标不被静默重定向。
- VM 新克隆不复用身份，旧 agent 不能写新 generation；未知/失联不当作零事件。
- guest/receiver 重启、ACK 丢失、重传、Loki 离线下归档导出与最终资源清理分别验证。
- writeup、分数与观测保留不依赖旧 VM 一直运行；完成归档不等于可以无条件删除取证资源。

验收报告必须区分源码检查、模拟/单元、真实数据库、真实 Docker 和真实 VM。不得用前几类
替代后者，也不能把已知采集边界描述为跨系统 exactly-once 或任意负载零丢失。

## 14. 首版决策清单

已确认：两种模式均可存在蓝队；Offensive 蓝队只读溯源，Adversarial 蓝队可按规则防守；
红蓝不同队、一对一对局、共享同一环境；蓝队先交 writeup；优先保持架构简单。

本文建议的默认值：比赛级固定模式、一对局一题、逐代 flag/固定目标、Offensive 红队受控
自助 reset、Adversarial 管理员审批 reset、蓝队实时读日志且可历史复盘。按这些默认值
推进时无需先建设通用规则引擎；若业务需要改变其中任一项，应先更新本文和相应验收矩阵。

实施时需运营提供的参数只包括：自助重置额度/冷却、writeup 截止和载体大小、日志保留期、
具体允许的防守入口，以及选定 VM 制品与部署位置。这些参数不得由模型猜测成生产配置。
