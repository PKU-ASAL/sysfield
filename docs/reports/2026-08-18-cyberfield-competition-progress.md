# CyberField 面向安全竞赛的阶段进展

> 汇报日期：2026 年 8 月 18 日
> 建议时长：10 分钟

## 一、Sysbox 与 CyberField

**Sysbox** 是真实网络环境的执行底座：根据 HCL 拓扑创建 Docker、Firecracker、libvirt 虚拟机及其网络，并负责这些资源的运行、观测和安全删除。

**CyberField** 是构建在 Sysbox 之上的沙箱控制平面，目标是把一份网络拓扑模板，稳定地复制为多套相互隔离、可初始化、可接入、可审计、可回收的真实环境。当前首先面向安全竞赛落地，后续同一套底座也可以服务大规模 Agent Rollout。

```mermaid
flowchart TB
    Admin["管理员 / 比赛平台"] -->|创建比赛与环境| CF["CyberField<br/>沙箱控制平面"]
    Runner["参赛者 / Agent Runner"] -->|申请连接与提交结果| CF

    CF -->|持久状态与任务| Store["PostgreSQL + River"]
    CF -->|创建与管理拓扑| Sysbox["Sysbox<br/>拓扑执行底座"]
    CF -->|下发访问权限| Ingress["Ingress Agent<br/>WireGuard 与网络隔离"]

    Sysbox --> Env["Sandbox<br/>Docker / Firecracker / libvirt"]
    Runner -->|受控网络访问| Ingress
    Ingress --> Env

    Env -.->|主机、网络与服务事件| Observe["外部观测系统"]
    CF -.->|关联身份与时间窗口| Observe

    classDef control fill:#e8f1ff,stroke:#2563eb,color:#172554;
    classDef runtime fill:#ecfdf5,stroke:#059669,color:#052e16;
    classDef actor fill:#fff7ed,stroke:#ea580c,color:#431407;
    class Admin,Runner actor;
    class CF,Store,Ingress control;
    class Sysbox,Env,Observe runtime;
```

核心边界很清楚：**Sysbox 负责把拓扑真正运行起来，CyberField 负责决定创建多少套、分给谁、何时开放、如何初始化、如何审计以及何时回收。**

## 二、比赛场景的技术路线

### 2.1 第一性原理

要支撑一场可重复的安全竞赛，平台需要解决五个基本问题：

1. **一致性**：不同队伍拿到的是同一版本的赛题。
2. **独占性**：每支队伍拥有独立环境，操作不会影响其他队伍。
3. **真实性**：环境中运行真实网络、主机和业务服务，而不是接口模拟。
4. **可判定性**：平台能够判断队伍是否完成目标，并知道结果来自哪套环境。
5. **可控性**：环境可以统一开放、审计、撤销访问和完整回收。

CyberField 的实现路线就是围绕这五点展开：

```mermaid
flowchart LR
    Template["赛题模板<br/>拓扑 + 初始化 + 验证"] --> Revision["不可变 Revision<br/>固定赛题版本"]
    Revision --> Competition["Competition<br/>队伍 + 赛题 + 规则"]
    Competition --> Matrix["队伍 × 赛题<br/>生成环境计划"]
    Matrix --> Allocate["分配独立身份与网段"]
    Allocate --> Build["Sysbox 构建真实拓扑"]
    Build --> Init["Ansible 配置服务<br/>并注入 Canary"]
    Init --> Verify{"服务与 Canary<br/>是否通过验证"}
    Verify -->|是| Ready["Sandbox Ready"]
    Verify -->|否| Replace["保留记录并替换失败环境"]
    Replace --> Build
    Ready --> Assign["绑定 Team、Challenge<br/>和 Sandbox"]
    Assign --> Open["统一开赛"]

    classDef source fill:#f8fafc,stroke:#475569,color:#0f172a;
    classDef action fill:#e8f1ff,stroke:#2563eb,color:#172554;
    classDef success fill:#ecfdf5,stroke:#059669,color:#052e16;
    classDef decision fill:#fff7ed,stroke:#ea580c,color:#431407;
    class Template,Revision,Competition source;
    class Matrix,Allocate,Build,Init,Assign action;
    class Ready,Open success;
    class Verify,Replace decision;
```

### 2.2 几个核心概念

| 概念 | 通俗解释 |
| --- | --- |
| **Competition** | 一场比赛的总容器，管理队伍、赛题、比赛状态、开放时间和保留策略。 |
| **Challenge** | 一道赛题，固定引用一个不可变的 Scenario Revision。 |
| **Scenario Revision** | 赛题环境的版本快照，发布后不再修改，保证环境可重复。 |
| **Sandbox** | 从赛题模板创建的一套真实、独立运行的环境。 |
| **Assignment** | “哪支队伍使用哪道题的哪套 Sandbox”的固定关系。 |
| **Connection** | 参赛者进入某个 Assignment 的受控连接。配置可以轮换，但不会改变 Sandbox。 |
| **Canary** | 每套 Sandbox 独有的成功凭证，用于判断队伍是否在正确环境中完成目标。 |

### 2.3 拓扑与赛题如何设计

一套赛题由三个部分组成：

- **拓扑定义**：HCL 描述节点类型、网络、链路、路由和服务位置，是环境结构的唯一事实来源。
- **初始化定义**：Ansible 安装和配置真实业务服务、设置赛题状态，并把该 Sandbox 独有的 Canary 投放到指定节点。
- **验证定义**：平台检查节点与服务是否健康、Canary 是否正确投放；全部通过后环境才进入 `Ready`。

因此，出题人关注的是“网络长什么样、服务如何运行、目标在哪里”；CyberField 负责把它可靠地复制和管理；Sysbox 负责真正创建底层资源。三者关注点互不侵入。

### 2.4 如何判定渗透成功

首版采用 Canary 作为统一判定方式：

1. 创建 Sandbox 时生成一个只属于该 Sandbox Generation 的随机 Canary。
2. Ansible 将 Canary 投放到赛题规定的位置，CyberField 只保存加密引用和摘要，不在普通 API 或日志中暴露明文。
3. 参赛者完成渗透后提交找到的候选值。
4. 平台结合 Team、Challenge、Assignment、Sandbox 和 Generation 进行验证并记录结果。

这样，其他队伍、其他 Sandbox，或者已经被替换的旧环境中的 Canary 都不能用于当前赛题。Canary 是通用的“目标达成证明”，复杂计分和排行榜可以作为上层比赛系统继续扩展。

### 2.5 如何限制绕过并审计行为

比赛环境采用三层网络策略：

- **Ingress Policy**：参赛者只能经 WireGuard 访问自己 Assignment 对应的 Sandbox，当前已真实验证。
- **Topology Policy**：赛题 HCL 决定 Sandbox 内部哪些节点和网络可以互通，基础能力已经具备。
- **Egress Policy**：默认禁止外连，仅按白名单开放必要的软件源、搜索或外部 API，试赛前需要完成实现和验收。

目标审计体系由多个独立系统组成：外部 OpenAI-compatible Gateway 记录 Agent 模型交互，SysArmor、Falco 或 Tetragon 记录主机行为，网络采集器记录 Flow 或 PCAP，场景服务保留业务日志，CyberField 记录平台操作和资源生命周期。CyberField 只负责用 Team、Challenge、Assignment、Sandbox、节点和时间窗口把这些证据关联起来，不集中复制所有原始数据。当前平台操作审计已经具备，其余数据源需要在试赛前接入。

需要明确能力边界：当 Runner 运行在参赛者自己的电脑上时，CyberField 可以约束和审计比赛环境内的访问，但无法单独阻止参赛者在环境外使用其他工具。若比赛要求所有模型调用受控，需要配合统一 Gateway 和比赛规则；若要求完全封闭，则需要另行提供受管 Runner 或受管终端。

## 三、管理员与参赛者如何使用平台

首版先提供 API，后续 Web 平台直接调用同一套接口。管理员和参赛者都不需要操作 Sysbox，也不需要为每次业务操作执行 `sudo`。

### 3.1 管理员视角

```mermaid
flowchart LR
    A["创建 Competition"] --> B["添加 Team 与 Challenge"]
    B --> C["冻结配置"]
    C --> D["执行容量与能力预检"]
    D --> E["批量准备独占 Sandbox"]
    E --> F{"是否全部 Ready"}
    F -->|否| G["诊断并替换失败项"]
    G --> E
    F -->|是| H["原子分配并统一开赛"]
    H --> I["查看状态与审计"]
    I --> J["结束比赛并撤销连接"]
    J --> K["保留复盘证据"]
    K --> L["销毁环境并归档"]

    classDef normal fill:#e8f1ff,stroke:#2563eb,color:#172554;
    classDef decision fill:#fff7ed,stroke:#ea580c,color:#431407;
    classDef terminal fill:#ecfdf5,stroke:#059669,color:#052e16;
    class A,B,C,D,E,G,H,I,J,K normal;
    class F decision;
    class L terminal;
```

关键原则是：环境在开赛前预创建，全部就绪后再一次性分配；单项失败只替换失败环境，不破坏已经成功的环境；结束比赛先撤销访问，再按保留策略回收资源。

### 3.2 参赛者视角

```mermaid
flowchart LR
    A["登录平台"] --> B["查看本队 Assignment"]
    B --> C["一次性下载<br/>WireGuard Profile"]
    C --> D["导入 WireGuard 客户端"]
    D --> E["使用本地 Agent 或工具<br/>访问专属 Sandbox"]
    E --> F["提交 Canary"]
    F --> G{"平台验证"}
    G -->|未通过| E
    G -->|通过| H["记录比赛结果"]
    H --> I["比赛结束<br/>连接自动撤销"]

    C -.->|配置遗失| R["重新生成 Profile<br/>旧连接自动撤销"]
    R --> D

    classDef normal fill:#e8f1ff,stroke:#2563eb,color:#172554;
    classDef decision fill:#fff7ed,stroke:#ea580c,color:#431407;
    classDef terminal fill:#ecfdf5,stroke:#059669,color:#052e16;
    class A,B,C,D,E,F,R normal;
    class G decision;
    class H,I terminal;
```

参赛者只接触比赛平台和 WireGuard 客户端。Profile 只能下载一次；重新生成只轮换网络连接，不会重建 Sandbox，也不会改变其中的服务和 Canary。

## 四、当前进度与下一步

### 4.1 已完成并实测

- 已打通 Scenario 发布、Sandbox 创建、Ansible 初始化、Canary 注入与验证、状态查询和资源回收。
- 已实现 PostgreSQL + River 持久任务，验证 API、Worker、Ingress Agent 和 PostgreSQL 重启或短暂故障后的恢复。
- 已通过 Docker Compose 部署 PostgreSQL、API、Worker 和唯一具有网络权限的 Ingress Agent。
- 已真实跑通 WireGuard Runner 接入、目标服务访问、跨 Sandbox 隔离、一次性 Profile、连接轮换和撤销。
- 已提供 Prometheus `/metrics`，覆盖 Sandbox 与连接状态、初始化耗时、失败分类和任务积压。

最近一次验证使用两套 `campus-easy` Sandbox，每套包含 Web 和 DNS 两个 Docker 节点：

| 验证指标 | 结果 |
| --- | ---: |
| Sandbox Ready | 2 / 2 |
| Compose 健康服务 | 4 / 4 |
| 目标 Sandbox 访问 | 通过 |
| 跨 Sandbox 非授权访问 | 0 次成功 |
| 测试结束后的活动 Lease | 0 |
| 测试结束后的 WireGuard Peer | 0 |
| 未完成 River Job | 0 |

以上是功能验收结果，长时间稳定性和容量上限仍需通过正式试赛测量。

### 4.2 已完成设计的试赛场景

近期目标是一场 **2 支队伍、2 道赛题、4 套独占 Sandbox** 的小规模试赛：

| 赛题 | 单套环境 | 两支队伍合计 |
| --- | --- | ---: |
| 小型赛题 | 3 个 Docker 节点 | 6 个节点 |
| 混合赛题 | 6 Docker + 3 Firecracker + 1 libvirt VM | 20 个节点 |
| **总计** | **4 套 Sandbox** | **26 个节点** |

四套环境必须全部 `Ready` 后才能分配和开赛，每支队伍独占每道赛题的一套环境。

### 4.3 后续工作安排

1. **固化工程基线**：完成领域化代码重组和全量回归，保持现有 Sandbox 能力不回退。
2. **完成比赛管理闭环**：实现 Competition 的冻结、预检、准备、原子分配、开赛、结束、归档，以及 Submission API 和权限控制。
3. **落地两套正式赛题**：完成 3 节点 Docker 场景和 10 节点混合场景，验证实际容量与初始化时间。
4. **补齐安全与审计**：实现 Egress Policy，并接入 LLM Gateway、主机事件、网络流量和业务日志中的最小可用组合。
5. **完成试赛验收**：验证并发接入、跨队伍隔离、故障恢复、环境替换、审计完整性和最终资源回收。

## 五、阶段结论

CyberField 已经完成单宿主机 Sandbox 的真实产品闭环，证明了“同一拓扑稳定复制、自动初始化、外部受控接入、跨环境隔离和可靠回收”这条技术路线可行。

下一阶段的核心不是继续增加零散底层功能，而是把现有能力组织成完整比赛流程，落地两套正式赛题，并用一次 2 支队伍的小规模试赛验证稳定性、安全性和审计效果。通过这一步后，再向更大规模比赛和多宿主机 Agent Rollout 扩展。
