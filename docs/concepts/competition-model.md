---
title: 比赛模型
description: 比赛、Match、Assignment、席位、账号与生命周期，以及它们之间的权限关系。
---

# 比赛模型

本页讲实体和规则，不讲操作步骤。管理员从建赛到关赛的流程见[运行一场比赛](../guides/run-a-competition.md)。

## 实体

| 实体 | 唯一含义 | 关键不变量 |
| --- | --- | --- |
| Campaign | 一场比赛：队伍、赛题 revision、时间窗、模式、重置与计分策略 | 生命周期单向推进；`open` 前不创建运行资源 |
| Team | 比赛内的参赛身份，拥有稳定的 `team_id` | 一个账号在同一比赛最多绑定一支队伍；队名不是关联键 |
| Match | 管理员与授权系统使用的比赛单元，聚合有序 Assignment | Offensive 每支红队一个；Adversarial 每个固定红蓝配对一个 |
| Assignment | 一道题的一次环境身份，拥有 topology、generation、progress_root | 只属于一个 Match；启动、停止、重置、导出都以 Assignment ID 操作 |
| Seat | Match 内的固定角色（红/蓝）或可撤销的观察者绑定 | 席位属于 Match，不属于单个 Assignment；计分、接入与观测授权都从席位解析 |
| generation | 同一个 Assignment 的一次运行代 | 重置/重建产生新 generation；成绩与进度按 progress_root 跨代延续 |
| progress_root | 计分与完成事实的谱系 | 同一 objective 跨 generation 只奖励一次；restore/fresh 决定是否沿用 |

模式只有两种：`offensive` 与 `adversarial`。Offensive Match 属于一支红队，蓝队可作为可撤销的只读观察者绑定；Adversarial Match 的红蓝席位在创建时固定。

## 生命周期

```text
draft → committed → open → closed → archived
```

| 状态 | 允许 | 禁止 / 资源 |
| --- | --- | --- |
| `draft` | 编辑比赛配置 | 不创建资源 |
| `committed` | 冻结模式、时间窗与基础策略；仍可受控增删赛题（至少一道）；可登记队伍；Offensive 可选择现有 Match，Adversarial 可创建固定配对 | 不启动运行资源 |
| `open` | 激活环境、提交当前 generation 的 flag、申请重置、统一开放/关闭赛题 | 移除赛题要求其全部环境已休眠且暂停完成 |
| `closed` | 停止新接入与计分提交；保留环境供取证 | 不再接受新提交或新激活 |
| `archived` | 保留成绩、事件与规范观测；异步清理运行资源 | 不能重新开赛；只有 `assignment_cleanup=complete` 证明释放完成 |

**关闭不是删除。** `closed` 只停止新的访问与计分，不删除比赛、成绩、事件、观测或运行资源；`archived` 才启动持久清理。清理完成前，历史与证据仍可读；HTTP 202 只表示事务已受理，不代表 peer、容器或拓扑已释放。

## 账号与报名

账号与参赛资格分离。本地密码、队伍 token 和可选 OIDC 登录共用内部账号及服务端会话；本地管理员可独立运行，`SYSFIELD_AUTH_MODE=oidc` 额外启用 OIDC，本地密码入口仍可用。账号暂停会阻断所有登录方式。

管理员导入“队名,邮箱”CSV，生成待激活账号、队伍及一次性邀请。邀请有效期由 `SYSFIELD_INVITATION_TTL` 决定（缺省 3 天），并始终以比赛关闭时间为上限：邀请、凭据和会话都不会活过它们所属的比赛。邮箱仅为辅助信息，不验证、不用于自动绑定或恢复；管理员自行分发邀请链接。链接有效期不超过 24 小时及比赛结束时间；GET 不核销，用户明确确认时原子签发仅显示一次的长期队伍 token 并建立浏览器会话。成功页保留 token 供选手保存，进入比赛不再要求再次粘贴。

长期 token 可重复登录，到本场比赛结束失效；换取最多 8 小时且不晚于 token/比赛结束的浏览器会话。会话仅限对应比赛队伍，不能扩大范围或继承管理员角色。开赛前可以登录等待，资源操作仍要求显式 `open`；环境激活失败不撤销登录。

管理员“重置访问凭据”会撤销旧 token、相关会话和该队 Agent 凭据，并产生新的领取邀请；队伍 ID、成绩和环境历史不变。邀请或 token 响应丢失时由管理员重新领取，不从数据库找回明文。

注册邀请码属于账号审批，不等于队伍激活邀请。OIDC 按 issuer+subject 验证身份，不按邮箱或队名合并。普通密码账号的自助注册默认关闭，可用 `SYSFIELD_LOCAL_REGISTRATION_ENABLED=true` 显式开启；关闭时持平台注册邀请码也不能注册，邀请码不会被核销。已有账号登录、管理员导入队伍、队伍激活邀请和 OIDC 登录不受影响。

## 席位与权限

红席可以获得攻击接入、提交当前 generation 的 flag，并按策略申请重置。蓝席与 Offensive 观察者只能读取和导出授权 Match 的观测，不能提交 flag、直接修改环境或取得攻击接入。Adversarial 蓝席可按策略提交需管理员审批的重置请求；Offensive 观察者不因此获得重置权。

重置是持久请求：执行前撤销旧接入，完成资源暂停后切换 generation，直到新环境 ready 才成功。Offensive 红席请求可按额度自动受理；Adversarial 参与席位的请求需要管理员审批。当前 generation 的 flag 才能提交；重置不消除已得分数，同一 objective 跨 generation 只奖励一次。

重置触发暂停时，若旧代 Apply 尚未记录 Run，且 worker 的权威目录确认拓扑不存在，控制面停止重送旧 Apply，记录并完成该次暂停，再推进重置。已有 Run 或缺少明确的不存在证据时，仍按原操作身份确认结果。

环境仍在停止或清理（`suspend_pending=true`）时，重置请求会被拒绝（`reset_suspending`），不会创建一个只能等待失败 suspend 的请求。切换回尚未完成清理的环境也会保留这一状态；应先按运维流程清理旧代，再重置。

正在清理旧代的重置可由管理员**放弃等待**：请求变为 `abandoned`，旧 generation 进入隔离（quarantined），不标记释放，也不再阻塞同队其他 Assignment 的激活；旧代的释放意图继续保留。只有 worker 最终给出释放证据后，隔离才解除。

旧代所在的 worker 不可达、或旧代的释放被运行时反复拒绝而永远凑不齐证明时，管理员可以**确认残留**（`POST /v1/assignments/{id}/generations/{generation}/residue`，必须带原因）。前提：有一个正在等待该代清理的重置；该代还没有被证明释放；并且满足下面两条之一：

- 该代所在的 worker 此刻不应答、已停用（cordoned、retired）或不在登记里；
- 该代的释放**连续返回“需要人工”**：最近至少 3 次已结束的释放尝试都以 `error_class=needs_operator` 结束，且没有任何一次成功（判定见 `reconcile.ReleaseNeedsOperator`，与运行视图的 `needs_recovery` 诊断同源）。此时 worker 本身是健康的，所以允许确认；运行时已经拒绝猜测，再重试只会得到同样的回答，而队伍被挡在“正在关闭”。其他错误类别（`unknown`、`retryable`）不算，仍在应答且仍在正常重试的释放一律拒绝，要走正常清理。

确认之后重置不再等待**这一代自己的**未完成操作、未注销的接入 peer 和缺失的暂停证明，推进到新一代；其他代次的这三项仍要满足，当前代永远不被豁免。新一代放置时回避该 worker（除非管理员另有指定）。证据（`residue.probe`）记录当时看到的：不可达时是探测结果；释放被反复拒绝时同时写下“worker 仍在应答”和释放卡住的原因，后来的人能看出当时确认的是什么。

确认**不是释放**：旧代的未完成操作仍在日志里并继续重试，接入 peer 仍然登记、地址仍被占用，子网和隔离仍被持有，管理端运行视图标出“已确认残留”；只有 worker 自己给出释放证据，系统才把残留标为已解决（`resolved_at`）。旧代的 flag 对新一代无效：提交只对照当前代的 flag。重复确认不产生新记录。

队伍登录 token 只用于换取可撤销的浏览器会话。Agent token 绑定 Assignment、scope、generation、成员关系和有效窗口。浏览器创建的 Agent 凭据原文只显示一次；接入包内的 Agent 凭据随加密的接入包保存，只允许提交 flag。红席只有在当前 Assignment `active=true` 且当前 generation 已 `ready` 时才能签发和使用 Assignment 绑定的 `flag:submit` 凭据；切换 Assignment 会在同一事务中撤销被停用环境及重新激活目标的旧提交凭据，避免同 generation 的旧 token 恢复有效。蓝席或观察者的历史观测读取、导出凭据不受 active/ready 限制，仍按 Match 绑定、成员关系、比赛窗口和观测授权校验。浏览器写请求使用 HttpOnly 会话、Origin 与 CSRF 校验。

**选手端操作凭据**（`SYSFIELD_PORTAL_TOKEN`）是另一类 bearer：绑定比赛和队伍，不绑定单个 Assignment，scope 固定为 `portal:read`、`environment:read`、`environment:activate`、`access:download`、`environment:reset` 和 `flag:submit`。它只能由拥有红席的队伍的浏览器会话签发；签发不要求当前环境 ready，以便在环境准备、失败或切换期间查看进度、切换赛题和下载接入包。它可以提交 flag，但每次提交仍在计分事务中按目标 Assignment 的 active/ready 校验，不满足时记为 `denied`。它不能创建或撤销凭据，也不能签发另一个操作凭据。原文只写入下载的平台使用 SKILL 包（单个 `sysfield-portal-ops` skill，含操作说明与零依赖脚本），网页端不再次展示；比赛关闭即失效，可随时撤销。由它代为签发的接入包 flag 凭据记录父凭据，随操作凭据一起撤销。重置前 Agent 必须取得用户明确同意。

## 赛题成员关系与历史

全局赛题目录与比赛内赛题清单是两层：全局验证过的 revision 不可变；比赛只引用已发布 revision，不直接引用本地目录。移除作用于整场比赛，至少保留一道赛题；所有关联环境休眠且暂停完成后才能移除。移除后，选手不能再查看题面、激活、提交、重置或读取观测；后台通过持久 journal 完成资源清理，历史保留在管理端、审计与归档中。

移除时管理员选择保留成绩或不计成绩：保留则继续计入排行榜；不计则排除该题相关成绩，但历史记录仍保留。旧环境 `assignment_cleanup=complete` 后，可重新导入相同 revision：

- **恢复进度（restore）**：继承最近一次进度、成绩与重置用量；同一 objective 不重复奖励。
- **重新开始（fresh）**：排除原成绩、隐藏原历史，重置进度与额度。

两种方式都创建新的 Assignment、flag 与运行身份，由选手主动激活；不恢复旧接入凭据或运行状态。`closed`、`archived` 比赛不能变更。全局版本删除仍拒绝任何比赛引用；比赛内退休不等于全局删除。

管理员可以单独暂停或归档一个 Assignment。暂停持久阻止选手激活，必须由管理员恢复；恢复不推进 generation，也不是内存/容器快照。归档只退休目标 Assignment 并回收其运行资源，保留成绩、事件与观测，不影响其他 Assignment；共享环境同时影响红蓝双方。

## 开赛计分

计分策略是 `committed → open` 的显式参数，开赛时与状态变更原子保存并冻结；默认固定分，亦可选择按解出顺序锁分的动态衰减。奖励、去重、提交审计、队伍进度与 B 榜规则见[计分与审计](scoring-and-audit.md)。
