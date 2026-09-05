# Agent 原生与访问设计

日期：2026-09-05
状态：待评审

CyberField 是靶场编排层。本文定义两件事：**「agent 原生」意味着什么**，以及**「访问」为什么是 CyberField 的核心领域而非外包的 gateway**。二者合起来，构成端到端测试的闭环——用一个 AI agent 作为参赛者，从建赛走到提交 flag 成功，作为持续回归的基线。

## 一、agent 原生：agent 就是参赛者

**核心判断：agent 原生 ≠ 平台为 agent 提供任何特有能力。** 恰恰相反——agent 是参赛者，和真人队伍完全一样。平台对它暴露的东西，和给真人的东西**完全相同**：

- 唯一入口：**接入包**（题面 task + wireguard profile + 环境概览）
- 唯一判定：提交 flag → `verify-flag`

中间「怎么一层一层打」是 agent 自己的事。DeepSeek Harness 自己读接入包、自己 SSH、自己携带工具链、自己攻击、自己提交。CyberField **不感知**它面对的是 agent 还是真人，也不需要感知。

接入包 = 题面（出题者写的「找 flag」任务描述）+ 访问凭证（profile）+ 环境概览（节点/IP）。三者都是「给参赛者的东西」，不是「agent 工具」；真人登录拿到的就是这一包。详见 `docs/design/scenario-authoring.md` 第三节之二。

这个定位是「简单」的来源：agent 原生不新增任何领域概念、任何接口、任何组件。它不是加功能，而是**让已有的「访问 + 判定」能力对 agent 生效**。`team` 表里的一条队伍，可能是一群学生，也可能是一个 harness agent——对平台无差别。

历史上做「agent 平台」最常见的失败，是平台中心主义：平台想着要给 agent 喂工具、管 agent 的进度、存 agent 的状态。那些都是 harness 自己的事（它是 everything-is-a-plugin，自带工具、计划、会话）。CyberField 一旦替 agent 做这些，就回到了「领域概念泛滥」的老路——那正是 main 版本复杂到要重构的原因。

## 二、交互框架：两个接口

CyberField 对参赛者（真人/agent 一视同仁）只暴露两个接口：

```
① 访问凭证下发   access 端点 → 接入包（题面 + profile + 环境概览）
② 提交判定      POST /v1/verify-flag → {valid, team_id, ...}
```

```
cyberfield（谁拥有哪个环境 + 凭证 + 判定）
    │  ① wireguard profile（唯一 entrypoint）
    ▼
harness agent（自主：读 profile → SSH → 一层层打 → 提交 flag）
```

**MVP 阶段，flag 提交走 ② 直接调 `verify-flag`**——把 CyberField 当临时判定端，闭环最快建立。CTFd 是后续演化：agent 提交给 CTFd，CTFd 再调 `verify-flag`。这不在 MVP 内，也不改变本文的框架。

## 三、访问是 CyberField 的核心领域

### 3.1 纠正一个错误定位

早期架构把访问写成「委托 gateway，CyberField 只持有租约记录」，并把 gateway 画成与 sysbox 平行的「可选伴生产品，不认识比赛」。这个定位**错了**：它把「访问编排」和「WireGuard 数据面」混成一个东西，整个外包出去。

「谁在什么时候访问哪个环境」本质是**比赛语义**，不可能不认识比赛：

- 它依赖 `assignment`（谁拥有哪个环境）——campaign 领域
- 它依赖 campaign 的 `open/closed` 窗口——比赛语义
- 它依赖「环境就绪才发凭证」——收敛的 `ready`

一个「不认识比赛」的 gateway 无法回答「这个人凭什么访问这个网段」——那正是访问的核心。外包出去，gateway 要么越界地知道比赛（定位就崩了），要么无法工作。

### 3.2 正确的切分：按「编排 vs 数据面」，不按「比赛 vs 网关」

真正通用、可以拆出去的只有 **WireGuard 数据面**：建隧道、路由、NAT、转发字节。这才是与比赛无关的基础设施。

| 层 | 职责 | 归属 |
|---|---|---|
| 访问编排 | 谁、何时、哪个环境、授予/吊销、profile 语义 | **CyberField 核心领域** |
| WireGuard 数据面 | 隧道、路由、NAT、转发 | adapter（接口化，可换实现） |

### 3.3 三层设计

```
internal/core/access/          ← 零 IO 领域，与 campaign/scenario/canary 平级
    lease.go      AccessLease：assignment → 状态(granted/revoked) + 窗口校验
    profile.go    Profile 语义：peer 身份 + allowed IPs（环境网段）
                  X25519 keypair 用标准库 crypto/ecdh（WireGuard 同源曲线）

internal/app/access/           ← 用例编排
    grant.go      GrantAccess：就绪? + 窗口? → 读 outputs → 生成 profile → 落 lease
    revoke.go     RevokeAccess

internal/adapter/wireguard/    ← 数据面（MVP 内置 wireguard-go，接口化）
    generate profile（wg config 序列化）
    register / deregister peer
```

**关键数据流**：profile 的 `allowed IPs`（参赛者能访问哪些 IP）来自**环境的真实网段**，网段来自 sysbox `GET /topologies/{t}` 返回的 `nodes[].address`。因此 `GrantAccess`：

```
1. core/access 校验：assignment 已 ready 且 campaign open
2. adapter/sysbox 读 topology nodes → 环境网段
3. core/access 生成 X25519 keypair + 分配参赛者 tunnel IP
4. adapter/wireguard 序列化 profile（wg config）
5. adapter/wireguard 在数据面注册 peer
6. adapter/postgres 落 access_leases
```

`core/access` 是纯逻辑（校验、keypair、profile 语义），零 IO；所有 IO 在 adapter。**「访问」作为核心组件，同时仍是零 IO 内核 + 薄适配**——和 `adapter/sysbox`、`adapter/postgres` 同一模式。

### 3.4 数据面：内置 wireguard-go，接口化

MVP 用 **wireguard-go**（WireGuard 官方用户态实现）作为进程内数据面。它通过一个窄接口暴露：

```go
type WireGuard interface {
    GenerateProfile(peer Peer, allowedIPs []string) (Profile, error)
    RegisterPeer(peer Peer) error
    DeregisterPeer(peerID string) error
}
```

将来要换成内核 WireGuard（调系统 `wg` 工具）或独立进程，只换 `adapter/wireguard` 这一个包，`core/access` 与 `app/access` 一行不改。这与其他 adapter 完全同构。

## 四、MVP 闭环

最小闭环，目标：**一个 agent 从建赛走到提交 flag 成功**。

```
1. 建赛      HTTP: campaign + team × scenario → assignment + canary（单事务）
2. 收敛      reconcile → sysbox apply → conditions ready
3. 凭证      access → wireguard profile
4. agent 接入 harness 读 profile → SSH 进环境
5. agent 打   自主（平台不介入）
6. 判定      submit flag → verify-flag → owner team 匹配
```

**闭环的判定标准很硬**：`verify-flag` 返回的 `team_id` 必须等于这个 agent 的 `team_id`。这一条同时验证了：

- 环境真的能攻击（agent 进去了、打到了）
- flag 真的在环境里（canary 生成注入链路对）
- 判定真的防串题（返回 owner 而非仅 valid）

一条链路测穿四个核心性质。

## 五、端到端测试闭环：agent 作为回归

在 MVP 闭环之上，`cyberfield` 的测试策略从「单元 + 集成」升级为「**agent 能否解出来**」：

- 每加一个场景，用 harness agent 打一遍，解不出来 = 场景或平台有缺陷
- 每改收敛/凭证/判定逻辑，用 agent 闭环回归
- 「agent 解出 flag」是比「测试全绿」更强的端到端信号——它证明的是一条真实链路，而非隔离的组件

闭环迭代的推进顺序，天然是「先让最简单场景被 agent 打穿，再逐步加复杂场景」。

## 六、实施路径

```
C0  发布用例 + publish 端点                            ← 建赛的前置，补遗漏
C1  建赛用例 + HTTP 端点（含 canary 生成注入链路）      ← 必经路的缺口
C2  场景迁移：test-small 迁移到 check/assert + provisioner
C3  core/access + app/access + adapter/wireguard        ← 访问，agent 接入入口
C4  闭环：harness agent 从建赛走到提交 flag 成功
C5  接入真实 sysbox（依赖 sysbox upsert apply 合并）
C6  归档清理：Decide 补 archived 分支 + archive 端点    ← 闭环的收尾
```

C0–C3 都不依赖 sysbox 的进一步动作，可以立刻做。C4 是 MVP 的验收点。C5 是接通真环境。C6 让闭环「打完能干净收场」——否则每次验证漏一次环境。

**C6 归档清理的关键**：`Decide` 现在对 archived campaign 的 pending assignment 处理是错的（会继续 `ActionCreate` / `CommitReady`）。补法是把归档语义全部下沉进 `Decide` 纯函数——archived campaign 的所有 assignment 走 `decideArchived`：有环境 → `ActionDestroy`；无环境 + pending → `CommitFailed(FailureAbandoned)`；无环境 + terminal → `wait`。归档用例薄到「改一个状态」，收敛器靠幂等的两轮收敛完成「销毁 + 放弃」。

## 七、不做的事

| 不做 | 理由 |
|---|---|
| MCP server / 平台提供 agent 工具 | agent 自主，平台只给凭证。平台中心主义是复杂度的根源 |
| agent 特有的领域概念（agent 队伍/任务/状态） | agent 就是 team，无差别 |
| 独立 gateway 服务 | 访问编排是 CyberField 核心；数据面是 adapter |
| CTFd 集成（MVP 阶段） | verify-flag 直接充当判定端，闭环优先 |
| 内核 WireGuard / 独立数据面进程 | MVP 内置 wireguard-go，接口已留 |
