# 架构差距与方向推演

日期：2026-09-07
状态：待评审
前置：`docs/architecture.md`（定位与边界）、`docs/design/gaps-and-remediation.md`（缺口清单）

本文回答一个问题：**接下来三个大方向（多队、多层拓扑、可观测性）会把 CyberField 推向哪里，哪里会污染现有边界，哪里是真能力缺口。**

## 一、现有边界的三层锚点

```
┌─ sysbox ──────────── 环境编排 · 不认识比赛 ┐   topology/node/network/image/provisioner/check/assert
├─ cyberfield ──────── 靶场编排 · 领域特定 ──┤   scenario/team/campaign/assignment/canary/access
└─ cyberfield-wg ───── 数据面 · 不认识比赛 ──┘   隧道/路由/NAT，只回答 key/peer/info
```

两个硬纪律贯穿所有推演：

1. **参考应用纪律**：CyberField 只用 sysbox 公开 API，不直连其 DB、不共享内部类型。它是 sysbox API 缺口的探测器。
2. **观测纪律**（`architecture.md` 217）：观测数据**只存有界元数据与外部引用，不存原始事件**。Tetragon 事件经 `(topology, node) → assignment → (team, scenario)` 映射后，CyberField 只留引用。

## 二、三个方向的冲击与边界污染风险

### 方向 1：多队独立环境 —— 风险低，架构已对

「每队独立环境」在当前架构里**已经天然成立**：`assignment = (campaign, team, scenario)` 确定性派生，`DeriveAssignmentID` / `DeriveTopologyName` / `DeriveTeamIndex` / `DeriveTunnelIP` 各自哈希出独立 id、topology 名、网段、隧道 IP。多队并行只是「多行 assignment 各自收敛」，决策幂等保证互不干扰。

**真差距不在模型，在规模验证**：架构文档预估上限 ~300 assignment，但从未实测过 30 队 × 10 题的收敛时延、sysbox 并发 apply 的背压、以及「全体就绪」硬时间窗下的尾延迟。这是「多队」方向第一步该做的——不是加功能，是压测。

**边界风险**：低。唯一要警惕的是「每队独立参赛者」若演变成 CyberField 管理参赛者实例（起 dsh 容器、管其生命周期），就会引入「agent 队伍/任务/状态」——`agent-native-and-access.md` 明确不做（agent 就是 team）。参赛者实例编排是**部署侧**的事，不是领域概念。

### 方向 2：多层拓扑 + 背景节点 + 真实场景 —— 风险低，差距主要在场景 HCL 表达力与多 canary

单节点（Struts2）到多层（dmz/internal 多网段、web/db/背景服务多节点、vulhub 多容器拓扑）的冲击：

| 维度 | 现状 | 多层要求 | 是否越界 |
|---|---|---|---|
| 拓扑表达 | 单 node 单 network | 多 node 多 network + link + 路由 | **否**——这是 sysbox 的能力，CyberField 只管发布 bundle |
| 连通性 | HCL 的 network/node/link 定义 | 同样是 HCL 定义 | **否**——连通性是场景作者的事，与 cidr 无关 |
| 每队地址 | `DeriveTeamIndex` 注入单个 team_index，HCL 派生单 /24 | HCL 用嵌套 `cidrsubnet` 从同一 team_index 切出多子网 | **否**——CyberField 仍只注入那一个 team_index，可能一行不改 |
| canary | 单 `canary_variable` | 多 flag / flag 藏在深层节点 | **否，但这是唯一的 CyberField 改动点：canary 注入从单值变多值** |
| allowed_ips | `DeriveAllowedIPs` 从 nodes 派生 | 多网段（dmz+internal 都可达） | **否**——已按 nodes 地址 /24 去重，天然多网段 |

**边界污染风险只有一个，要盯住**：**CyberField 不得硬编码「多层网段布局」**。当前 `DeriveTeamIndex` 返回 `10.200.<n>` 的第三段，隐含了「一层 /24」的假设；多层若让 CyberField 去规定「dmz 用第 N 段、internal 用第 M 段」，就把「赛题作者的布局自由」抢走了——那正是 sysbox `cidrsubnet`/`cidrhost` 要解决的东西。

**正确做法**：CyberField 只注入**每队唯一标识**（一个 team_index 或 team base CIDR），多层布局交给 HCL 用 `cidrsubnet` **嵌套派生**：

```hcl
variable "team_index" { type = number }

resource "sysbox_network" "dmz" {
  cidr = cidrsubnet(cidrsubnet("10.200.0.0/16", 8, var.team_index), 2, 0)  # 每队 /24 再切 dmz
}
resource "sysbox_network" "internal" {
  cidr = cidrsubnet(cidrsubnet("10.200.0.0/16", 8, var.team_index), 2, 1)
}
```

这跟现在「注入 team_index + HCL 用 cidrsubnet」是同一哲学。**关键区分**：靶场内部连通性是 HCL 的 network/node/link 定义的，cidr 只是给这套连通拓扑「分配地址」，wg 接入看到的 allowed_ips 是这些地址的投影。所以多层对 CyberField 的编排层**几乎零改动**——唯一实质改动是 canary 注入从单值变多值（若多层藏多 flag）；多层网段派生靠 HCL 嵌套 `cidrsubnet` 天然表达，CyberField 领域模型不必动。

### 方向 3：可观测性（Tetragon/Falco + 流量保存）—— 风险高，最容易污染边界

这是三块里**边界污染风险最高**的，因为「观测」天然诱惑 CyberField 去「接管数据」。

**3a. Tetragon/Falco 系统日志检测** —— 边界已有锚点（`architecture.md` 217），守住即可：

- Tetragon/Falco 是**外部观测系统**，跑在宿主机（eBPF）或节点内，**不是 CyberField 组件、不是 sysbox 组件**。
- CyberField 只做**观测编排**：建立 `(topology, node) → assignment → (team, scenario)` 的映射，把「观测目标」和「归属」关联起来，落 `observations` 表存**引用**（`source + external_ref + metadata`），**不存事件原文**。
- 缺失的是 `GET /v1/assignments/{id}/observations` 的读路径（缺口清单 #4），以及「Tetragon 事件如何挂到 assignment」的采集侧约定——后者是**部署/集成**问题，不该进 CyberField 领域。

**3b. wireguard 流量保存** —— 这是**唯一需要重新界定边界**的点，因为流量经过数据面：

- 数据面 `cyberfield-wg` 的契约是「不认识比赛、只转发字节」。**保存流量内容（明文 pcap）会破坏这条边界**——一旦数据面开始按 assignment 归类、落 pcap 文件，它就「认识比赛」了。
- 正确切分：**「镜像字节」是数据面的通用能力，「存储与归属」是观测基础设施的事**。
  - 数据面可以暴露一个**比赛无感的镜像口**（把解密后的明文流量镜像到一个 tap/veth，或直接抓 `cfwg0` 明文侧），就像交换机 port mirroring——它不知道也不关心流量属于谁。
  - 观测基础设施在镜像口上抓包、落 pcap、按 `(tunnel IP → assignment)` 映射归属。这个映射 CyberField 已经能提供（`DeriveTunnelIP` + access lease 里 peer↔assignment）。
  - 若要抓**加密**流量，则直接在数据面 UDP 51820 外层 tcpdump，同样不进数据面代码。

**一句话边界原则**：可观测性让 CyberField 增加的是「观测引用 + 归属映射」，不是「采集、解析、存储」——那些永远在外部。

## 三、边界污染的深层判断

三个方向里，**真正的边界风险集中在「数据/观测」而非「编排」**：

1. **编排侧（多队、多层拓扑）边界是稳的**：因为「谁拥有哪个环境」的派生已经确定性化，加队、加层都不改领域模型，只是 `Derive*` 的粒度与 HCL 的复杂度增长。风险点仅是「别把布局抢进 CyberField」——守 `cidrsubnet` 哲学即可。

2. **观测侧是新的边界前线**：当前架构文档只在 `observations` 表和 217 行埋了「引用」的钩子，但**「流量」这个观测维度从没被显式界定过**。流量的特殊性在于它**穿过数据面**，而数据面是「最不该认识比赛」的那层——所以必须用「镜像口（比赛无感能力）＋外部采集（比赛感知归属）」切开，而不是让数据面去 pcap。

3. **一个隐藏的架构问题**：`observations` 表和 `assignment_events` 表目前是**平行**的两套 append-only 记录，但「事件账」（收敛生命周期）与「观测」（运行期安全事件）其实是两个不同频率、不同来源、不同保留策略的东西。混在一个「观测」概念下会重新长出旧系统的「日志表」。建议明确：**事件账 = CyberField 自己的收敛轨迹（存原文，保留）**；**观测 = 外部系统的引用（不存原文，可能短保留）**。二者不要合并。

## 四、实施方向（分阶段）

### 阶段 A：把已知缺口补齐（不引入新领域）
- 窗口时间校验、masterKey 强制（P0）
- reset、observations 读路径、outputs 透传（P1）
- workspace 残留清理、endpoint 配置（P2）
- 架构测试补「cyberfield-wg 不含比赛词汇」（P3）

### 阶段 B：多队规模压测（方向 1）
- 30 队 × 10 题的收敛压测，测 sysbox 并发 apply 背压、全体就绪尾延迟、失败隔离。
- 目标：验证「决策幂等 + 每 assignment 独立收敛」在 300 量级是否成立，找出 sysbox 侧或 CyberField 侧的瓶颈。

### 阶段 C：多层拓扑（方向 2）
- 引入一个多层场景（如 vulhub 的多容器拓扑），验证「注入 team_index + HCL 嵌套 cidrsubnet」能否表达多层。
- canary 从单 flag 扩到多 flag/多敏感变量（若多层藏多 flag）。
- 验证 access 的 allowed_ips 多网段（DeriveAllowedIPs 已按 nodes 派生，实测多层）。

### 阶段 D：可观测性（方向 3）
- **观测引用**：实现 observations 读路径，约定 Tetragon/Falco 事件的「外部引用」格式。
- **流量镜像**：先定边界——数据面加「明文镜像口」（比赛无感），观测基础设施在镜像口抓包落 pcap，CyberField 只提供 `tunnel IP → assignment` 的归属映射。
- 明确事件账 vs 观测的分离（第三节第 3 点），避免重蹈旧系统「日志表」覆辙。

## 五、结论

- **多队**：模型已对，缺的是规模实证，不是重构。
- **多层拓扑**：缺的是「场景 HCL 的表达力」与「多 canary 注入」，不是新领域、不改 CyberField 编排模型；守住「CyberField 只注入 team 标识、连通性与布局归 HCL」。
- **可观测性**：边界风险最高，关键是**把「采集/存储」留在外部，CyberField 只做「引用 + 归属映射」；流量保存必须用「数据面比赛无感的镜像口」切开，而不是让数据面 pcap**。
