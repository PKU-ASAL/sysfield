---
title: 运行一场比赛
description: 管理员从准备赛题、建赛、开赛，到暂停恢复单个环境、关赛与清理的流程。
---

# 运行一场比赛

实体与规则见[比赛模型](../concepts/competition-model.md)。赛题的编写与导入见[赛题编写](scenarios.md)。

本文是管理员运行一场比赛的流程与操作语义。实体、生命周期状态机和权限不变量见[比赛模型](../concepts/competition-model.md)；提交与计分见[计分与审计](../concepts/scoring-and-audit.md)。本文不重新定义模型规则；两者冲突时以模型为准。

## Offensive 流程

### 准备赛题

先导入包含 `sysbox/` 子目录的赛题 bundle；发布后 revision 不可变，比赛只引用已发布的 revision，不直接引用本地目录。

```sh
./sysfield scenario import --dir ./my-scenario
```

创建运行资源前，须在目标 Sysbox 宿主完成[制品预检](scenarios.md#建赛前的目标宿主预检)，并导出 `SYSFIELD_PREFLIGHT_HOST=local`；`campaign up` 在发布前会对每道题再跑一次同样的预检，未设该变量即拒绝。CLI 不会自动拉取或构建缺失镜像。

### 创建比赛

比赛配置包括名称、模式、时间窗、并行环境上限和重置策略；`offensive` 是默认模式，每支导入队伍都是红队。

CLI 的 `./sysfield campaign up -f <yaml>` 执行完整的预检、发布、建赛、登记、开赛并等待就绪，不只创建草稿；先完成目标宿主预检，再使用自己的比赛配置。管理控制台可以分别完成这些步骤。队伍 ID 是平台内部标识，不要求使用学号；管理员导入或添加队伍后分发一次性邀请，队伍激活后领取长期 token。

### Campaign YAML

格式示例见 [`campaigns/campaign.example.yaml`](../../campaigns/campaign.example.yaml)。该文件用于 CLI 批量编排，不等同于只创建草稿。

| 字段 | 规则 |
| --- | --- |
| `campaign_id`、`teams[].id` | CLI 配置使用小写资源 ID；管理控制台可以生成 ID |
| `name` | 比赛显示名，缺省同 `campaign_id` |
| `teams`、`scenarios` | 至少一支队伍和一道赛题；赛题写 `campaigns/scenarios/prod`、`test` 下的目录名（见 [`campaigns/README.md`](../../campaigns/README.md)），不带路径；已退役的题只能用 `scenario import --dir` 导入 |
| `mode` | `offensive` 或 `adversarial`，默认 `offensive` |
| `matches` | Offensive 通常省略，队伍登记时自动创建 Match；Adversarial 必须显式列出红蓝配对和赛题 |
| `disclosure` | `low`、`mid` 或 `high` |
| `reset_max`、`reset_cooldown_seconds` | 选手重置额度与冷却；额度为 0 时禁用选手请求 |
| `window_open_offset`、`window_close_offset` | 相对执行建赛命令时刻的偏移，支持 `s`、`m`、`h`；缺省 `-1m` 与 `6h` |
| `scoring_policy` | 可选；`fixed` 或 `{mode: locked_exponential, minimum_percent, half_life_teams}`。缺省与管理端「开赛」对话框一致：动态衰减，最低分 90%、半衰 5 支队伍。开赛时冻结，之后不能修改 |
| `release_rules` | 可选；按赛题名给出 `mode`（`auto`、`force_open`、`force_closed`）与 `prerequisites`（同一 YAML 内其他赛题名），规则见[赛题发布与解锁](#赛题发布与解锁) |

赛题发布不创建环境；环境在队伍登记或 Adversarial Match 创建时建立，在比赛开放且选手激活后运行。

`campaign up` 总是在开赛请求里写明计分策略：缺省动态衰减（最低分 90%、半衰 5 支队伍），与[计分与审计](../concepts/scoring-and-audit.md#开赛计分策略与锁分)一致；YAML 写 `scoring_policy: fixed` 或不设置最小值时才用固定分。旧客户端省略策略仍得到固定分，那是兼容路径，CLI 不再走它。

### 队伍、Match 与环境

登记一支红队时，平台在一个事务中创建一个属于该红队的 Match、一个固定红席、按赛题顺序排列的 Assignment，以及每个 Assignment 当前 generation 所需的 flag 摘要和观测归属。实体关系见[比赛模型](../concepts/competition-model.md#实体)。

`committed` 冻结模式、时间窗与策略，不启动资源；管理员仍可受控调整赛题清单。进入 `open` 后，红队首次登录才激活环境：平台从赛题顺序的前面开始，激活数量不超过 `max_active_per_team`，默认并行上限为 1。切换到另一道题时，只有并行席位已满才暂停旧环境，再准备目标环境。

因此“加入队伍”不是参赛步骤，管理员不需要为每道题单独建对局。一个 Match 的初始题目清单在登记或配对创建时确定；`committed/open` 阶段可追加赛题环境，固定席位和既有环境归属不变。

### 参赛者与管理员操作

红队首次登录后才触发环境激活与收敛。红席可以获取本队当前环境的攻击接入、提交当前 generation 的 flag，并在策略允许时申请重置。

管理员可以在比赛工作区查看所有 Match 和 Assignment，并对具体环境执行启动、停止、重置和状态检查。重置会撤销旧接入、轮换 flag、保留成绩与历史观测，只有新环境重新就绪才算完成。暂停、恢复与单环境归档的语义见[比赛模型](../concepts/competition-model.md#赛题成员关系与历史)。

### 关赛与清理

关闭（`closed`）停止新接入与计分，保留运行环境供取证；归档（`archived`）保留成绩、事件与规范观测，再经持久清理流程释放运行资源。只有所有 Assignment 的 `assignment_cleanup=complete` 后才认为环境、接入和拓扑已经释放。

```sh
./sysfield campaign down -f campaigns/my-offensive.yaml
```

`campaign down` 归档该比赛；`campaign clean` 归档并等待资源释放完成，`campaign status` 查看各环境状态。归档不删除比赛记录。重新开始全新的联测应使用新的比赛 ID；不要把清空数据库或游标当作归档替代；废弃隔离实例也须先完成有归属的资源回收与备份确认。

## Adversarial 流程

`adversarial` 由管理员在 Match 页面明确创建固定的红蓝配对，并选择该 Match 的初始赛题；后续可在 `committed/open` 阶段追加赛题。席位在创建后固定，不能事后替换、追加，或把同一道题分配给同一红队的另一配对。蓝席拥有该 Match 全部环境的只读观测权限；重置请求需要管理员审批。不同配对生成不同 Match 和观测租户，不能互相查询或导出。

```yaml
mode: adversarial
scenarios:
  - L1-struts2
  - L2-records-intranet
teams:
  - id: red-alpha
    name: Alpha
  - id: blue-one
    name: Blue One
matches:
  - scenario: L1-struts2
    red_team_id: red-alpha
    blue_team_id: blue-one
  - scenario: L2-records-intranet
    red_team_id: red-alpha
    blue_team_id: blue-one
```

Adversarial 适合需要明确红蓝对手的比赛；如果只需要红队攻击和可选观测蓝队，使用 `offensive`，由管理员在 Match 级按需绑定观察者。

## 赛题发布与解锁

发布顺序与依赖关系分离。本节只说明发布规则的操作语义；上线迁移与回滚见[部署](upgrade.md#升级与回滚)，不要在仍有比赛运行时为启用本功能重启服务或执行迁移。

### 使用方式

- **建赛**：选择赛题后，在“发布顺序与前置条件”中调整顺序，为每题选择模式与前置题。建赛一次提交完整规则，不存在先开赛再补规则的窗口。
- **开赛前**：比赛赛题页可编辑全部当前赛题的顺序、前置关系和模式；即使已创建 Match，也不改写历史环境归属及其 ordinal。
- **比赛中**：勾选一道或多道题、填写原因，选择“统一开放”“统一关闭”或“按前置条件开放”。变更影响该比赛所有对应环境及之后加入的队伍；开赛后不允许重排现有名单或改写依赖图，导入新题时可为新题配置规则。
- **参赛者**：锁定题显示原因和未满足的前置题，不加载题面、接入或 Agent 凭证控件；提交 flag 后刷新解锁结果。开放只是允许访问，由选手自行切换，仍受并行环境上限约束。
- **接入包与平台使用 SKILL**：红席激活后可下载接入包（ZIP 含 `wg0.conf`、`AGENTS.md`、`skills/` 和 `.env`；`.env` 中的 Agent 凭据只允许提交 flag），也可在「平台使用 SKILL」页下载选手门户技能包（ZIP 含 `AGENTS.md`、单个 `skills/sysfield-portal-ops` skill（`reference/` 操作说明与 `scripts/` 零依赖 Python 调用脚本）和 `.env`；`SYSFIELD_PORTAL_TOKEN` 可查看进度、切换赛题、下载接入包、提交 flag 和申请重置）。两个包都按秘密文件处理；切换、重置或归档后旧接入包失效，操作凭据到比赛结束失效。每次下载技能包签发新凭据，旧凭据保留到撤销。

## 三种模式

| 值 | 含义 |
| --- | --- |
| `auto` | 同一 Match 的所有前置题均完成后开放；无前置题时开放 |
| `force_open` | 忽略前置完成情况，统一允许访问 |
| `force_closed` | 无论是否完成前置题，统一禁止访问 |

展示顺序不是依赖关系；移动题目不会隐式创建 A → B 关系。切回 `auto` 后，不满足前置条件的 Match 会重新锁定。`force_open` 不绕过账号/席位、比赛生命周期、环境归档、单环境管理员暂停或运行资源清理约束。

## “完成”的精确定义

依赖属于比赛内不可变 `revision_id`，不是同名题目或全平台目录。对当前题所属的**同一 Match**，读取各前置题的当前 Assignment；该 Assignment 当前 `progress_root` 中，声明的每个 flag objective 均已有 `score_awards(kind='flag')`，才算完成。

- 多前置题为 AND；零分 objective 也必须提交；不以总分、全场首解或其他队伍完成情况替代。
- Offensive 按该队 Match；Adversarial 按固定红蓝配对 Match 的红席成绩。另一 Match 的解题不传播。
- 重置 generation 不清除同一进度谱系的完成情况；隐藏计分不撤销完成事实。已完成的前置题之后被统一关闭，也不抹掉事实。
- 无 flag 的题不能作为自动前置题；拒绝循环、自依赖、重复或跨比赛依赖。
- 每个 Match 必须分配当前题的全部前置题。仍被当前题依赖的前置题不能移除、单独归档或 `fresh` 重开；先处理后继题。`restore` 沿用既有进度语义。

## 关闭与重新开放

关闭操作在一个事务内保存规则、递增版本、记录操作者/原因和幂等结果，并对将变为锁定的 Assignment：

1. 禁用 active，登记现有 `suspend_pending`/intent revision；不删除 Match 当前映射，不改成绩或 generation。
2. 撤销 access leases 和 API credentials，删除已准备的接入包。
3. 拒绝尚未审批的 reset；若已有 `pending/running/rebuilding` reset，则**整批拒绝**并返回 blockers，不进行部分关闭。
4. 由既有协调器、reconcile/journal、WireGuard 撤销流程异步完成实际停止，不引入第二条资源执行路径。

HTTP `202` 表示事务已受理，不等于 peer 和容器已清理。管理面板通过 `suspend_pending` / `release.closing` 显示收敛状态；已有连接可能持续到撤销/清理循环完成。API/网关在下一次请求即检查发布策略；不能收回用户此前已下载的题面或复制到本地的信息。

再次开放不会自动激活环境、恢复旧凭证或复活旧接入包。单环境 `admin_paused` 保持独立，需按原流程恢复；快速切换沿用已有 intent/journal 语义，资源不能越过旧暂停清理屏障。

## API、持久化与 CLI

接口细节以 [OpenAPI](../../services/match/api/sysfield.v1.yaml) 为准：

- `PUT /v1/campaigns/{campaign_id}/scenario-release-rules`：开赛前完整替换当前名单的顺序和规则，不增删赛题。
- `POST /v1/campaigns/{campaign_id}/scenario-release`：批量变更 mode。
- `GET /v1/contestant/assignments/{assignment_id}/scenario`：按当前席位和解锁状态读取题面；旧 revision 读取接口也执行发布检查。

两个写接口要求管理员浏览器会话、`expected_version`、`idempotency_key` 和非空 `reason`。相同请求重试返回原结果；同 key 不同请求或旧版本返回 409。需要刷新后重新确认的冲突不能当作成功。

迁移 `028_scenario_release.sql` 增加 roster 的 `release_mode` 与复合外键依赖表，扩展操作流水。默认 `auto`、无依赖，因此原比赛默认行为不变；依赖外键指向保留的 `campaign_scenarios`，不指向可删除的全局 `scenarios`。归档导出包含规则、依赖和发布操作。

可用性按需批量计算，不保存易失真的 unlocked 布尔值。激活、评分、接入包、租约、凭证、reset 和后台 apply admission 均在自身边界检查；观测读取/导出经 API 和 gateway 检查，管理员历史查阅不受参赛者锁定限制。

`scenarios` 的顺序决定初始展示顺序；YAML 短名在发布后转换为不可变 revision。未配置规则时兼容原行为。全体题均锁定且无 active 环境时，`campaign up` 显示“等待管理员发布赛题”，而不是等待 ready 超时；解锁不会自动增加运行环境。

## 管理操作确认

比赛列表和概览中的归档操作均须确认：归档后不能重新开赛，接入撤销，运行资源异步清理，成绩、事件和观测历史保留。

队伍页“重置访问凭据并生成邀请”前会确认目标队伍。该操作撤销旧 team token、由它建立的浏览器 session 和该队 Agent 凭据，并生成一次性邀请链接；旧 session 立即失效。邀请原文只在签发响应中显示，由管理员分发；队伍激活后领取新的长期 token，队伍 ID、成绩和环境历史不变。独立的“撤销队伍登录 session”只撤销 session，不撤销长期 token；持有有效 token 的用户仍可重新登录，也不会因此暂停账号。

添加队伍及批量导入限于 `committed/open` 且尚未到关闭时间。窗口打开期间到达关闭时间也会禁止提交；服务端最终准入。确认操作提交期间禁用重复点击，失败保留错误和重试入口。

队伍页支持上传 CSV/TXT 或粘贴“队名,邮箱”名单。预览只解析数据，点击“完成导入”才创建；部分失败保留逐行错误与原输入，已创建队伍及邀请仍同步到列表。邀请默认隐藏，原文只在当前队伍页内存中临时保留，不写入浏览器持久存储。

“导出激活链接”为选中的未激活队伍重新签发邀请并下载 CSV，旧的未使用邀请失效；已激活队伍不参与选择，服务端仍核验签发资格。支持当前页全选和全部筛选结果选择，每次最多 500 队。管理员读取比赛详情时，每支队伍的 `activated` 必须明确返回 `true` 或 `false`，不能省略 `false`；非管理员响应继续隐藏此字段。字段缺失不能作为未激活的依据。

## 动态赛题操作的影响范围

比赛内移除赛题作用于全场比赛。确认窗口展示受影响对局及当前环境数量，退休历史不计入当前环境数；读取失败时不能确认。保留成绩继续计入排行榜；不计成绩排除该题相关成绩，历史仍留给管理员审计。选手失去访问后，资源仍需异步清理，清理完成前不能重新导入相同版本。

Offensive 导入分别展示比赛清单新增版本数和所选对局新增的休眠环境数。Adversarial 导入只更新比赛清单，之后到对局页添加环境；固定席位和其他对局不变。恢复进度继承最近一次进度、成绩与重置用量，同一目标不重复奖励；重新开始排除旧成绩并对选手隐藏旧历史。

移除若被服务端拒绝，窗口提供阻塞环境详情链接，供管理员检查停止、暂停或重置状态；前端计数不构成执行许可，最终以服务端事务检查为准。

## 查看重置前后的日志

管理员在比赛“日志分析”选择 Match 后打开 Grafana Explore，默认查询最近一小时；勾选“查询整个比赛时间窗”可覆盖开始至当前/结束时间，包含重置前的代次。同一次查询仍限定所选 Match，不跨租户合并；赛题退休后管理员仍保留历史查询。

蓝队在观测工作区选择 G0/G1 等代次：历史代次默认完整起止区间，当前代次默认最近 24 小时；可选进程执行/退出/内核探针事件类型。查询后固定范围，刷新只重读当前页；查看最新事件时将结束时间设为现在并重新查询。

在线查询按不超过 24 小时的时段和服务端签名游标分页，提供上一页、下一页和下一个时段。服务端按分钟取页；某一分钟无事件时，网关查出后面最近一条并从那里继续；所选范围后无事件时直接结束，长时间无事件不会耗尽前端最多 60 个空页的跳过次数，也不漏记录。代次起止边界保留纳秒精度。在线查询完成仅表示所选范围在 Loki 中已遍历，不证明 canonical 归档完整；需要归档证据时使用代次导出。

## 比赛结束后的验证与上线检查

1. 先在隔离实例备份、还原数据并试迁移；应用、gateway、前端作为同一版本验证，不能只替换 UI。
2. `028` 会修复旧版“暂停误删当前映射”造成的唯一且未退休的环境映射。若同一 Match/revision 存在多个非退休历史环境，迁移会拒绝并要求人工核对，不会猜测保留哪一个。
3. 验证 A+B → C：另一队不能共享解锁，零分 flag 也参与判定；验证全锁仍可登录、新加入队伍继承规则。
4. 激活 C 后统一关闭：检查新请求拒绝、凭证失效、接入包撤销、peer 注销、容器停止，成绩和观测保留；重新开放后必须重新切换/领取接入。
5. 验证 reset 阻塞导致整批回滚、冲突和重试、进程重启后的清理恢复，以及只读蓝席/观察者和旧接口不能绕过。
6. 真正的 Sysbox/WireGuard、Docker、Linux 挂载和在线迁移测试必须在隔离宿主进行，不能用现有比赛充当测试环境。

真实数据面验收入口：`make e2e-scenario-release`。需要显式的已验证 `SYSBOX_IMAGE`，并仅能在空闲隔离宿主串行运行；范围和前提见[E2E 测试地图](../../tests/e2e/README.md)。

## 比赛日常操作

账号审批、报名、配对、赛题增删、开场、重置与结束操作见[比赛运行](../concepts/competition-model.md)。归档保留历史；只有 `assignment_cleanup=complete` 表示对应环境、接入和拓扑已释放，HTTP 202 只代表持久受理。

### 管理员单环境暂停、恢复与归档

操作目标是单个 Assignment，不改变全场赛题目录或其他环境；红蓝共享环境会同时受影响。操作要求管理员会话、CSRF、原因、幂等键及确认时的 generation/control_version。

- **暂停**：设置管理员锁、撤销接入与凭据，经 journal 停止资源；不是内存快照。
- **恢复**：比赛仍在进行、暂停和 peer 注销完成后，按原 generation 准备环境；不恢复旧凭据，不停掉别的环境腾位。失败环境仍需显式重置。
- **归档**：永久退休该 Assignment，清理各 generation 的运行资源，保留成绩与证据；不自动生成取证 ZIP。

执行中的 reset 与控制操作互斥。控制器重启后从持久工作继续；不要手工删除任务来解除状态。
