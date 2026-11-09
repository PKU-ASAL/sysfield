# 比赛模型与定义

Campaign 定义一场比赛的队伍、赛题 revision、时间窗、模式和重置策略。

普通用户名/密码账号与受信任 OIDC 账号均可凭比赛码报名；账号须已批准。管理员仍负责固定 Match 席位及受控环境增删。账号与报名规则见下文，不以赛事宣发或未合并提案替代平台能力。

## 账号与报名

账户资格与比赛资格独立。角色 `contestant/admin/super_admin` 和状态 `pending/approved/suspended` 分开管理。

| 入口 | 现行行为 |
| --- | --- |
| 受信任 OIDC | 新账号验证后 approved；已有 pending/suspended 状态不会因登录被覆盖 |
| 用户名/密码 | 无邀请码时 pending；管理员审批或注册时原子核销有效邀请码后 approved |
| 注册邀请码 | 管理员签发、单次、24 小时有效，原文仅返回一次；不用于加入比赛 |
| 比赛码 | 已批准账号首次加入具体 Campaign 时使用；轮换不撤销已有报名 |

普通密码账号可在两种认证模式中使用，不等于本地 bootstrap 超级管理员。用户名为 2–32 位小写字母、数字、下划线或短横线，以字母开头；密码为 16–1024 字节，实际限制以 API 校验为准。密码修改核验当前密码并撤销会话；OIDC 会话不能调用本地改密。

用户不自行选择 team ID、红蓝席位或计分收款方。首次报名在 Campaign 容量锁内校验资格与比赛码，创建或复用唯一内部 team；重试幂等，暂停账号仍拒绝进入比赛和使用凭据。

## 生命周期

比赛按以下顺序推进：

`draft → committed → open → closed → archived`

- `draft`：编辑比赛配置。
- `committed`：模式、时间窗等基础策略冻结；赛题顺序与发布规则仍可编辑；管理员可增删赛题（至少保留一道）；Offensive 导入可选择现有 Match；Adversarial 导入只更新比赛赛题，再在对局页添加到 Match。追加的新环境先保持休眠。不启动运行资源。
- `open`：比赛窗口开放，红队登录后激活环境；仍可管理赛题。只要任一环境处于活跃、重置或暂停未完成状态，就拒绝移除该题。
- `closed`：停止新的接入和计分提交。
- `archived`：保留成绩、事件和观测，等待资源清理完成。

## Match、Assignment 与席位

Match 是管理员和授权系统使用的比赛单元，包含按赛题顺序排列的多个 Assignment 环境。

- `offensive`：每支红队一个 Match。Match 有一个固定红席，蓝队可以作为可撤销的只读观察者绑定到 Match。
- `adversarial`：每个固定红蓝配对一个 Match。红席和蓝席在创建时确定，Match 内的所有环境共用这组席位。
- Assignment 通过环境归属指向唯一 Match。环境的启动、停止、重置和观测导出使用 Assignment ID。
- 席位属于 Match，不属于单个 Assignment。计分、接入和观测授权都从 Match 席位解析。

Offensive 用户首次报名必须提交比赛码；平台在容量锁下核验当前比赛码、账号资格，并创建或复用该用户的唯一内部 team，并按比赛赛题顺序创建该队全部 Assignment。比赛开放后，首次选择比赛按展示顺序激活前 `max_active_per_team` 道已解锁且可激活的题，默认并行上限为 1；切换题目时，只有并行席位已满才暂停旧环境。

报名后的账号审批与暂停仍按[账号与报名](#账号与报名)执行。team token 仅用于尚未绑定用户的兼容内部队伍。

## 权限

红席可以获得攻击接入、提交当前 generation 的 flag，并按策略申请重置。蓝席或 Offensive 观察者只能读取和导出授权 Match 的观测，不能提交 flag、直接修改环境或取得攻击接入。Adversarial 的蓝席可按策略提交需管理员审批的重置请求；Offensive 只读观察者不因此获得重置权。

重置是持久请求：执行前撤销旧接入，完成资源暂停后切换 generation，直到新环境 ready 才成功。`offensive` 红席请求可按额度自动受理；`adversarial` 参与席位的请求需要管理员审批。

同一 objective 在一个 Assignment 的多个 generation 中只奖励一次。当前 generation 的 flag 才能提交，重置不会清除已得分数。

## 赛题发布

赛题支持按同一 Match 的全部前置题完成情况自动解锁，也支持管理员在赛中统一开放或关闭。发布顺序与依赖关系分离；关闭保留成绩，异步收敛接入和环境。精确规则、API、CLI 和迁移注意事项见[赛题发布与解锁](scenario-release.md)。

## Campaign YAML

格式示例见 [`campaigns/campaign.example.yaml`](../campaigns/campaign.example.yaml)。该文件用于 CLI 批量编排，不等于只创建草稿：`campaign up` 会执行制品预检、发布、建赛、登记并开赛，具体步骤见[比赛运行](campaign.md)。

关键字段：

| 字段                                        | 规则                                                                                   |
| ------------------------------------------- | -------------------------------------------------------------------------------------- |
| `campaign_id`、`teams[].id`                 | CLI 配置使用小写资源 ID；管理控制台可以生成 ID。                                       |
| `teams`、`scenarios`                        | 至少一支队伍和一道赛题；赛题使用 `scripts/lib.py` 中的短名。                           |
| `mode`                                      | `offensive` 或 `adversarial`，默认 `offensive`。                                       |
| `matches`                                   | Offensive 通常省略，队伍登记时自动创建 Match；Adversarial 必须显式列出红蓝配对和赛题。 |
| `disclosure`                                | `low`、`mid` 或 `high`。                                                               |
| `reset_max`、`reset_cooldown_seconds`       | 选手重置额度和冷却时间。额度为 0 时禁用选手请求。                                      |
| `window_open_offset`、`window_close_offset` | 相对于执行建赛命令时刻的时间偏移，支持 `s`、`m`、`h`。                                 |

赛题发布不会创建环境；环境在队伍登记或 Adversarial Match 创建时建立，在比赛开放和选手激活后运行。

## 赛题变更与历史

区分全局赛题目录与比赛内赛题清单。当前 main 的全局版本删除拒绝任何比赛引用；比赛内移除只退休成员关系并保留历史，不能据此推断全局版本可删除。

Offensive 导入全局版本时可选择现有 Match；未选中的 Match 不追加环境。新增版本进入比赛赛题集合，后续报名自动获得该题。也可为此前未选中的 Match 补充已有赛题。

Adversarial 的“导入赛题”只把版本加入比赛，不分配对局。在对局页选择红蓝队与初始赛题创建 Match；同一红蓝配对只创建一次，后续通过该对局的“添加赛题”追加比赛中已有的赛题。已有配对在新建表单中提供“前往添加赛题”入口。固定席位和既有 Assignment 归属不变。

移除作用于整场比赛，至少保留一道赛题。所有关联环境都休眠且完成暂停后才能移除；以前做过题不阻止移除。移除后，赛题不再显示在选手对局中，也不能再查看题面、激活、提交、重置或读取和导出观测。后台通过持久 journal 完成清理。管理员可选择保留成绩或不计成绩；环境历史和规范观测仍保留在管理端、审计及归档中。

旧环境的 assignment_cleanup=complete 后可重新导入相同 revision。Adversarial 在把该题添加回原 Match 时选择历史进度；只导入到比赛不会改变原有进度或成绩。恢复模式继承最近一次进度、成绩和重置用量，同一 objective 不重复奖励；重新开始模式排除原成绩、隐藏原历史并重置进度和额度。两种方式都创建新 Assignment、flags 和运行身份，由选手主动激活，不恢复旧接入凭据或运行状态。closed 和 archived 比赛不能变更。

Adversarial 用户报名只创建内部参赛身份，比赛大厅显示“已报名，等待管理员配对”。管理员创建固定红蓝 Match 后进入正常参赛流程；报名和登录不会启动 adversarial 环境。等待状态从当前固定席位投影，不能由用户选择或补席。

管理员可以单独暂停或归档一个 Match 的 Assignment。暂停持久阻止选手激活，必须由管理员恢复；恢复不推进 generation，也不是进程内存/容器快照恢复。归档不移除整场比赛的赛题，只退休目标 Assignment 并回收其运行资源；保留已有成绩、事件与观测，不影响其他 Assignment。共享环境同时影响红蓝双方。
