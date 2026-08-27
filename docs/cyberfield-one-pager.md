# CyberField · campaign-L3-easy 攻防演练

**真实网络环境的沙箱控制面** — 把一份网络拓扑模板，稳定复制成 N 套相互隔离、可初始化、可接入、可审计、可回收的真实环境，支撑攻击方与防守方的真实攻防演练。

## 章程

- **性质**：黑盒攻防演练（内部赛），参赛者只获得公开入口地址，内部拓扑、服务与漏洞不披露
- **角色**：攻击方与防守方两类独立角色
- **接入**：每队一套独立靶场 + 一份专属 WireGuard 配置，凭据单次下载、专人保管
- **攻击方目标**：从公开入口沿真实攻击路径横向移动，取回本队专属 Canary，全程保持业务可用
- **防守方目标**：守护靶场业务，依托平台态势感知做受限恢复
- **评分（满分 100）**：正确 Canary 70 + 业务可用性 30；破坏性行为每次 -30，累计最低 0
- **禁止**：攻击靶场之外 / 破坏关键服务与证据 / DoS / 植入后门 / 泄露答案
- **判定**：以结合观测的评估裁定

## 参与规模与级别

- **规模**：pilot 试赛，2 支队伍 × 1 道题（`campaign-L3-easy`）；早期规划为 2 队 × 2 题 × 4 套独占 Sandbox（合计 26 节点）
- **级别**：实验室内部试点，非公开赛。目标是验证「同一拓扑稳定复制、自动初始化、跨环境隔离、可靠回收」的技术路线，尚未大规模运营

## 攻防闭环

```mermaid
flowchart LR
    subgraph provisioning["Provisioning"]
        A["发布<br/>不可变 Revision"] --> B["编排<br/>PostgreSQL + River"] --> C["初始化<br/>Ansible"]
    end
    subgraph runtime["Runtime"]
        D["接入<br/>WireGuard"] --> E["攻防对抗"]
    end
    subgraph teardown["Teardown"]
        F["回收"]
    end
    G["观测<br/>Falco / Tetragon / SysArmor"]

    C -->|就绪| D
    E -->|结束| F
    D -.->|事件流| G
    E -.->|事件流| G
```

*图 1：CyberField 端到端沙箱生命周期。实线为控制流，虚线为贯穿运行期的观测事件流。*

## 拓扑与赛题

### 规模与性能

**测试环境**（单宿主机，实测）

| 项 | 规格 |
| --- | --- |
| CPU | Intel Core i7-9700 @ 3.00 GHz，8 核 / 8 线程（单 socket），Turbo 4.7 GHz |
| 内存 | 32 GB（31.1 GiB，实测可用 ~22 GB），Swap 2 GB |
| OS / 内核 | Linux 6.8.0（x86_64） |
| 部署 | Docker Compose；控制面 7 容器（API / Worker / Ingress / Sysbox API + Agent / Postgres / Web） |
| 实测负载 | 5.74 / 4.92 / 4.16（1/5/15 min，8 核）；含控制面与 3 个无关的 containerlab FRR 路由器，非 CyberField sandbox 基线 |

**Workload 与容量**（场景资源取自 `topology.hcl`；预留 ~8 GB 给系统 + 控制面，可用 ~24 GB；内存按 2–4×、核数按 1.5× 预留余量；每队独占一套 Sandbox）

| 场景 | 定位 | 单套资源 | 内存约束套数（2–4×） | CPU 约束套数（1.5×，8 核） | 瓶颈 |
| --- | --- | --- | --- | --- | --- |
| `test-small` | 小型试赛 | 3 × Docker · 768 MB · 3 vCPU | 8–16 | 1–2 | **CPU** |
| `campaign-L3-easy` | pilot 试赛 | 5 × Docker · 2.0 GB · 5 vCPU | 3–6 | ~1 | **CPU** |
| `test-mixed` | 混合 + 云原生 | 6 Docker + 3 Firecracker + 1 libvirt · 4.0 GB · 10 vCPU | 1–3 | <1（超订阅） | **CPU** |

> `test-small`（2 节点 Web + DNS）未声明节点资源，仅用于早期功能验证，不参与容量估算。

> 结论：在 32 GB / 8 核单宿主机上，**CPU 是比内存更紧的约束** —— `test-mixed` 单套 10 vCPU 经 1.5× 余量需 ~15 核，已超 8 核；`campaign-L3-easy` 在 8 核上仅能跑 ~1 套。上表为声明资源叠加余量后的估算，未计入具体运行时开销，需基准测试确认。

**Scaling 估算**

> **可支撑节点数 ≈ 物理核数 ÷ 1.5**（每节点声明 1 vCPU，核数预留 1.5× 余量）：8 核 ≈ 5 节点、16 核 ≈ 10 节点、32 核 ≈ 21 节点，随核数线性扩展；内存（可用 ~24 GB，按 2–4× 余量 ≈ 15–30 节点）在 ~30 核之前不是瓶颈。

```mermaid
xychart-beta
    title "节点容量随 CPU 核数扩展（含 1.5× 余量）"
    x-axis [8, 16, 32, 64]
    y-axis "最大节点数" 0 --> 50
    line "CPU 约束（1.5× 余量）" [5, 10, 21, 42]
    line "内存约束（~3× 余量）" [20, 20, 20, 20]
```

### 典型环境（`campaign-L3-easy`）

5 节点、Docker-only，按 5 个安全 zone 分层：

```mermaid
flowchart LR
    subgraph ingress
        edge["edge · 公开入口"]
    end
    subgraph dmz
        portal["portal · S2-045 RCE"]
    end
    subgraph internal
        cache["cache · Redis 未授权<br/>存 records 凭据"]
    end
    subgraph ops
        monitor["monitor · Grafana 文件读"]
    end
    subgraph data
        records["records · Canary"]
    end

    edge --> portal
    portal --> cache
    portal --> records
    monitor --> records
```

- 三层 tier 防火墙隔离：选手只有 `edge` 一个入口；`portal` 仅被 `edge` 访问；`cache`/`monitor` 仅被 `portal` 访问；`records` 仅对应用层开放
- 攻击链：`edge → portal`（S2-045 拿 shell）→ 从 Redis 读 records 凭据 或 经 Grafana 读文件 → 访问 `records` 取回 Canary

| 节点 | 漏洞 | 用途 |
| --- | --- | --- |
| portal | Struts2 **S2-045** RCE | 命令执行，获取立足点 |
| cache | Redis **4.0.14 未授权访问** | 读取 records 凭据 |
| monitor | Grafana **CVE-2021-43798** 任意文件读取 | 读取敏感文件 |

单点漏洞均为入门级（有公开 PoC），区分度在**真实环境 + 多跳横向移动 + 不破坏业务**。

## 防御体系

防御策略沿「检测 → 决策 → 响应」三阶段组织，逐层递进：

1. **采集检测（感知）** — 以可插拔的多观测源（Falco / Tetragon / SysArmor 等）采集系统调用事件日志，生成初步检测信号，为防守方提供态势感知；观测源由 `observation` 领域统一抽象，新增 provider 无需改动上层。
2. **防御操作面（决策）** — 在拓扑内部署控制平面，向防守方开放接口；防守方可据此执行受限恢复（如重启业务服务），不能修改拓扑、不能主动阻断。
3. **响应阻断（响应，预留）** — 由 sysarmor 提供主动阻断能力，本次初步比赛暂缓。

```mermaid
flowchart LR
    subgraph s1["① 采集检测"]
        A["多观测源<br/>Falco / Tetragon / SysArmor"]
    end
    subgraph s2["② 防御操作面"]
        B["控制平面接口<br/>防守方受限恢复"]
    end
    subgraph s3["③ 响应阻断（预留）"]
        C["sysarmor 主动阻断"]
    end
    A -->|检测信号| B -.->|暂缓| C
```

## 平台底座

平台以六条第一性原理为设计约束：

| 原理 | 含义 | 实现机制 |
| --- | --- | --- |
| **一致性** | 不同队伍拿到同一版本赛题 | 不可变 Scenario Revision，发布后不再修改 |
| **独占性** | 每队一套独立环境，互不影响 | 独立 Sandbox + 独立网段 + WireGuard 隔离接入 |
| **真实性** | 运行真实网络与主机，非接口模拟 | Sysbox 承载 Docker / Firecracker microVM / libvirt VM |
| **可判定性** | 判定目标达成，且结果归属明确 | Canary 按队伍 + 环境 + 代际校验 |
| **可评估性** | 行为意图与真实效果可交叉印证 | Agent 行为 × 观测数据按身份 / 时间对齐 |
| **可控性** | 环境可统一开放、审计、回收 | 开放 / 审计 / 撤销 / 回收的全生命周期 API |

## 架构

CyberField 以控制面为核心，将拓扑执行、环境运行、接入与观测解耦为独立底座：

```mermaid
flowchart TB
    subgraph CF["CyberField 控制面"]
        direction LR
        API["API<br/>场景发布 · 编排 · 查询"]
        Worker["Worker<br/>任务调度 · 初始化执行"]
        Store["PostgreSQL + River<br/>状态 · 任务队列"]
    end
    subgraph Exec["执行底座"]
        direction LR
        Sysbox["Sysbox<br/>拓扑执行"]
        Ansible["Ansible<br/>初始化 · Canary 注入"]
    end
    subgraph Env["沙箱环境（每队独立）"]
        Nodes["真实节点<br/>Docker / Firecracker / libvirt"]
    end
    subgraph Edge["接入 · 观测"]
        direction LR
        Ingress["WireGuard Ingress<br/>受控接入"]
        Obs["Falco / Tetragon / SysArmor<br/>观测"]
    end

    CF -->|"创建 · 初始化"| Exec
    CF -->|"下发访问权限"| Ingress
    Exec -->|"运行"| Env
    Ingress -->|"接入"| Env
    Env -->|"事件流"| Obs
    CF -->|"审计 · 身份/时间关联"| Obs
```

- **控制面**：API + Worker 决定创建多少套、分给谁、何时开放、如何初始化、如何回收；PostgreSQL + River 承载持久状态与任务队列
- **执行底座**：Sysbox 将 HCL 拓扑落地为真实节点（Docker / Firecracker / libvirt）；Ansible 负责服务初始化与 Canary 注入
- **沙箱环境**：每队独占一套相互隔离的真实环境，仅经 WireGuard 受控接入
- **接入与观测**：Ingress Agent 是唯一持有网络权限的组件；观测源采集事件，控制面按身份 / 时间关联做评估

代码实现为领域导向的模块化单体：`domain`（有界上下文）→ `transport`（HTTP）→ `infra`（适配器），依赖单向指向消费者定义的端口；`pgx` 仅限 PostgreSQL 适配器，`os/exec` 仅限 Ansible 与 Ingress Agent。

`Go · Sysbox · PostgreSQL · River · Ansible · WireGuard · Falco · Tetragon · SysArmor · Docker Compose`

## 当前状态

**已跑通**：场景发布 / Sandbox 复制 / Ansible 初始化 / Canary 注入校验 / WireGuard 隔离接入 / 跨环境隔离实测 / 可靠回收

**路线图**：防守方判分 / 控制平面接口 / Egress 策略 / 观测接入 / Web UI

---

`github.com/pku-asal/cyberfield`

## 附录：Q&A

**Q1：试题有难度计划吗？**

| 难度 | 场景 | 节点 | 形态 | 定位 |
| --- | --- | --- | --- | --- |
| L1 验证 | `test-small` | 2 | Docker | 单跳（Web+DNS） |
| L2 入门 | `test-small` | 3 | Docker | 短链（网关→应用→数据库） |
| L3 试赛 | `campaign-L3-easy` | 5 | Docker | 3 个 Vulhub 漏洞 + 多跳横向 |
| L4 混合 + 云原生 | `test-mixed` | 10 | Docker + Firecracker + libvirt | 混合 substrate + 云原生微服务拓扑 |

**Q2：当前 5 节点，公开赛能上几十个节点吗？**

能，但瓶颈在算力。每节点声明 1 vCPU，核数预留 1.5× 余量后 **可支撑节点数 ≈ 物理核数 ÷ 1.5**：当前 8 核单机 ≈ 5 节点（与校内部署吻合）。上"几十个节点"（30–50）需 **45–75 核**；内存按 2–4× 余量约 24–80 GB。技术上平台支持，前提是算力扩容、多宿主机部署与超配基准测试。

**Q3："真实环境 + 多跳横向移动"在拓扑上怎么实现？**

- **真实环境**：Sysbox 承载真 Docker / Firecracker microVM / libvirt VM（非接口模拟），节点上跑真实服务（Struts2、Redis、Grafana）
- **多跳横向移动**：5 个 zone（ingress → dmz → internal/ops → data）逐层默认 drop 的防火墙，把攻击路径硬约束为 `edge → portal → cache/monitor → records`，每一跳都要真实拿下当前节点才能继续

**Q4：比赛定位？**

面向**真实网络渗透与防御**的攻防演练，基于「真实环境复制 + 多跳攻击链 + 可观测评估」三大特性的竞赛设计：攻击方取回 Canary 判定、防守方依托观测做受限恢复、Agent 行为与观测数据对齐评估。

**Q5：校内赛 vs 公开赛规模预估？**

| | 校内 pilot（当前） | 公开赛（预估） |
| --- | --- | --- |
| 队伍数 | 2 队 | 10–20 队 |
| 场景 | `campaign-L3-easy` 5 节点 | 5–10 节点/套 |
| 总节点 | 10 节点 | 10 队 × 10 节点 ≈ 100 节点 |
| 核数（1.5×） | ~15 核 | ~150 核 |
| 内存（2–4×） | 8–16 GB | 80–160 GB |
| 部署 | 单宿主机 | 多宿主机 |

算力公式：**核数 ≈ 总节点 × 1.5；内存 ≈ 总节点 × 0.4 GB × 2–4**。
