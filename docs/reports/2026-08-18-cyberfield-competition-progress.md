# CyberField 面向比赛的阶段进展汇报

> 汇报时间：2026 年 8 月 18 日
> 建议时长：10 分钟

## 一、项目目标

CyberField 是构建在 Sysbox 之上的沙箱控制平面，目标是把一份网络拓扑模板，稳定地复制为多套相互隔离、可初始化、可接入、可审计、可回收的真实环境。

当前首先面向安全竞赛落地，后续同一套底座也可以服务大规模 Agent Rollout。CyberField 只负责环境与访问编排，不替代 Sysbox，不托管参赛者 Runner，也不自研模型代理或 EDR。

```text
比赛平台 / Runner
       |
       v
CyberField API + Worker ---- PostgreSQL / River
       |                         持久状态与任务
       +---- Ingress Agent ---- WireGuard / 防火墙
       |
       +---- Sysbox ---------- Docker / Firecracker / libvirt
```

## 二、当前关键进展

目前已经真实验证了单宿主机的 Sandbox 产品闭环。面向一场比赛，可以从管理者和参赛者两个视角理解。

### 1. 管理者如何创建赛题和管理比赛

管理者的完整操作流程是：

```text
制作赛题模板
-> 创建比赛并添加队伍、赛题
-> 赛前预检并批量创建独占靶场
-> 全部 Ready 后统一分配并开赛
-> 查看运行状态和审计数据
-> 结束比赛、撤销访问、保留证据
-> 销毁靶场并归档比赛
```

1. **制作并发布赛题。** 管理者用 HCL 描述节点、网络和服务拓扑，用 Ansible 描述服务配置、Canary 投放与验证。发布后形成不可变版本，保证所有队伍使用同一版赛题。
2. **创建比赛。** 管理者先创建 Competition，再添加参赛队伍和 Challenge，并为每道题选择对应的赛题版本。配置确认后冻结，避免开赛前后被临时修改。
3. **准备比赛环境。** 管理者发起预检，平台检查宿主机容量、运行时能力、地址池和场景完整性；检查通过后，为“队伍 × 赛题”的每个组合创建一套独占 Sandbox。
4. **等待平台自动就绪。** CyberField 调用 Sysbox 创建真实拓扑，通过 Ansible 安装和配置服务、注入每套环境独有的 Canary，并完成服务检查。所有环境都达到 `Ready` 后才统一建立分配关系并允许开赛。
5. **比赛期间统一管理。** 管理者通过平台 API 查看各环境状态、初始化耗时、失败分类、连接状态和任务积压；必要时可以撤销或重新生成某支队伍的连接，但不会改变其 Sandbox 和赛题数据。
6. **结束和回收。** 结束比赛时，平台先撤销全部参赛连接并保留环境用于复盘；保留期结束后，再统一销毁拓扑、回收地址和网络规则，同时保留必要的比赛、提交和审计记录。

其中，赛题发布、Sandbox 批量创建、自动初始化、状态查询、访问撤销、故障恢复和资源回收的底层能力已经完成并实测；Competition 的冻结、预检、原子分配、开赛和结束等完整管理流程已经完成设计，是下一阶段重点实现的业务层能力。当前先提供 API，后续 Web 管理界面直接调用同一套接口。

### 2. 参赛者如何接入和提交结果

参赛者不需要使用 CyberField CLI，也不接触 Sysbox 或宿主机。完整参赛流程是：

```text
登录比赛平台并查看自己的赛题
-> 一次性下载 WireGuard Profile
-> 导入 WireGuard 客户端
-> 使用本地 Agent 或工具访问专属靶场
-> 提交 Canary 或比赛结果
-> 比赛结束后连接自动失效
```

1. **查看个人赛题。** 参赛者登录平台后，只能看到分配给本队的 Assignment，以及每道赛题的状态、连接入口和有效时间。
2. **一次性下载连接配置。** 参赛者点击“连接靶场”，平台生成完整 WireGuard Profile。该文件只允许下载一次，其中只包含当前 Assignment 对应的目标网段。
3. **从本地接入靶场。** 参赛者将 Profile 导入常用 WireGuard 客户端，即可让本地 Claude Code、其他 Agent 或人工工具访问真实服务。平台不托管 Runner，也不要求参赛者改变自己的工具链。
4. **严格限制访问范围。** 网关在服务端把连接与 Team、Assignment、Sandbox 网段和有效期绑定。我们已经实测，参赛者能够访问自己的目标服务，但不能访问另一支队伍或另一套 Sandbox。
5. **丢失配置时安全轮换。** Profile 无法再次查看；参赛者可以申请重新生成。新连接生效后旧 Lease 自动撤销，只改变接入凭据，不会重建 Sandbox，也不会改变服务和 Canary。
6. **提交与判定。** 参赛者提交找到的 Canary 候选值；平台按照 Team、Challenge、Assignment、Sandbox 和 Generation 验证并记录结果。跨环境、旧环境或错误值不能通过。完整 Submission API 属于本轮试赛需要补齐的比赛层功能。
7. **配合行为审计。** 比赛可要求 Agent 使用统一的外部 LLM Gateway Token；再结合主机事件、网络流量和业务日志，把模型交互和环境响应关联到本队、本题和本次运行。比赛结束后，平台自动撤销连接，队伍另行提交 Session 或 Writeup 用于复盘。

从这两个视角看，CyberField 已经打通的是 **赛题模板 -> 独立靶场 -> 自动初始化 -> 真实接入 -> 网络隔离 -> 故障恢复 -> 资源回收**；接下来要补齐的是围绕这些能力的完整 Competition 管理和 Submission 流程。

## 三、已部署场景与运行结果

前一阶段部署的是 `campus-easy` 验证场景。每套 Sandbox 含 2 个 Docker 节点：一个 Web 服务节点和一个 DNS 节点；每个实例使用独立 `/24` 网段，并通过 Ansible 完成初始化和 Canary 校验。

我们同时创建了两套该场景，重点验证从“创建环境”到“外部 Runner 接入”再到“撤销和清理”的完整链路。

| 验证项 | 结果 |
| --- | --- |
| 两套 Sandbox 独立创建并进入 Ready | 通过 |
| WireGuard Profile 一次性下载 | 通过 |
| Runner 访问目标 Sandbox 服务 | 通过 |
| Runner 访问另一 Sandbox | 被拒绝 |
| Profile 轮换后旧 Lease 撤销 | 通过 |
| API / Worker / Ingress Agent 重启恢复 | 通过 |
| PostgreSQL 短暂断开后任务恢复 | 通过 |
| 回收后无 Peer、Runner Namespace 和临时链路残留 | 通过 |

最近一次完整验证的收尾状态为：2 个 Sandbox 保持 `Ready`，测试 Lease 全部撤销，River 任务全部完成，WireGuard Peer、临时 Runner Namespace 和临时链路均为 0，Compose 的 4 个服务均健康。

平台已提供 Prometheus 标准 `/metrics`，目前覆盖：

- Sandbox、Connection、Access Lease 和初始化任务的状态数量；
- 初始化平均耗时和失败分类；
- Job Intent 与 River Job 的积压状态；
- 最老 River Snooze 的等待时间。

这些结果证明单机闭环已经成立，但它们是阶段验收结果，还不能替代长时间运行的 SLO 和容量压测。

## 四、两队伍、两赛题试赛方案

下一阶段计划组织一场小规模真实试赛：2 支队伍、2 套赛题，每支队伍独占每套赛题的一个 Sandbox，共预创建 4 套环境。所有环境全部 `Ready` 后，平台再一次性完成分配并开放比赛，不允许部分环境先开赛。

| 赛题 | 单套组成 | 两份副本 |
| --- | ---: | ---: |
| 小型赛题 | 3 个 Docker 节点 | 6 个 Docker 节点 |
| 混合赛题 | 6 Docker + 3 Firecracker + 1 libvirt VM | 20 个节点 |
| 合计 | 4 套 Sandbox | 26 个节点 |

实施时坚持三个约束：四套环境全部 `Ready` 后再统一开赛；分配关系一旦建立，每支队伍独占自己的两套环境；如果某一套环境创建失败，只替换失败项，已经成功的环境保持不变。当前比赛生命周期、容量模型和接口边界已经完成设计；完整 Competition 编排和两套正式 Scenario 仍是下一阶段实施内容。

## 五、如何防止绕过比赛环境

我们把约束分为控制面、接入面、拓扑面和出口面四层：

| 层面 | 主要措施 | 当前状态 |
| --- | --- | --- |
| 控制面 | 管理员与队伍身份分离；队伍只能访问自己的 Assignment；关键操作记录审计事件 | 基础模型与接口已实现，完整 Competition RBAC 待补齐 |
| 接入面 | 一次性 WireGuard Profile；一个 Connection 对应一个 Assignment；网关按 Lease 和目标 CIDR 执行服务端防火墙规则 | 已真实验证 |
| 拓扑面 | 每个 Sandbox 独立网段；内部链路、路由和区域策略由不可变 HCL 描述并由 Sysbox 执行 | 基础能力已实现，正式赛题策略待验收 |
| 出口面 | 默认拒绝，只按域名白名单开放依赖仓库、搜索或必要 API；禁止访问管理网、其他 Sandbox 和云元数据地址 | 已完成设计，待实现真实策略与测试 |

参赛者不会获得 CyberField 管理接口、Sysbox 身份、宿主机权限或底层资源标识。客户端 Profile 中也只包含当前 Assignment 的目标网段；真正的安全边界由网关服务端规则执行，而不是依赖客户端自觉遵守 `AllowedIPs`。

需要明确一个边界：**CyberField 的目标是约束并重建参赛者在比赛环境内的行为，但在 Runner 运行于参赛者自有电脑时，无法仅靠 Sandbox 阻止其在环境外使用其他工具或模型。** 当前已经能证明平台操作、连接归属和网络隔离；完整行为证据仍依赖后续接入主机、网络、模型和业务侧数据。若比赛要求所有模型调用也必须受控，需要同时采用比赛规则、统一 LLM Gateway Token、提交证据校验；若要求强制阻断一切环境外行为，则必须进一步提供受管 Runner 或受管终端，这不属于当前 CyberField 的职责。

## 六、如何审计参赛者行为

审计采用“多源采集、统一关联、数据各归其主”的方式：

```text
模型交互  -> 外部 OpenAI-compatible Gateway
主机行为  -> SysArmor / Falco / Tetragon
网络行为  -> Flow / PCAP 采集
业务行为  -> 场景服务日志
平台操作  -> CyberField Audit Event
```

CyberField 不复制所有原始遥测数据，只保存关联关系、时间范围、采集健康状态和外部查询引用。各类数据统一绑定到：Competition、Team、Challenge、Assignment、Sandbox、Sandbox Generation、逻辑节点和时间窗口。

当前已经具备平台资源状态、生命周期事件和基础操作审计；LLM Gateway、SysArmor/Falco/Tetragon、网络流量与业务日志 Adapter 属于试赛前待接入内容。采集状态必须明确显示为 `ready`、`degraded`、`failed` 或 `unsupported`，不能把缺失数据标记为采集成功。

Canary 同样用于结果可信性：每个 Sandbox Generation 生成独立 Canary，经 Ansible 投放；判定时只校验候选值摘要，并绑定 Team、Challenge、Assignment 和 Sandbox。跨环境或已被替换环境中的 Canary 不能通过验证。

## 七、剩余工作与近期里程碑

试赛前还需要完成以下关键工作：

1. **代码结构收敛**：先固化当前稳定基线，再按 Catalog、Sandbox、Initialization、Access、Competition、Observation 重组领域边界，避免比赛逻辑侵入通用调度内核。
2. **Competition 完整编排**：实现创建、冻结、预检、准备、原子分配、开赛、结束、保留和销毁 API，以及完整 RBAC 和幂等审计。
3. **两套正式赛题**：完成 3 节点 Docker 场景和 10 节点混合场景，重点验证 Firecracker、libvirt、初始化和资源容量。
4. **出口控制与审计接入**：实现默认拒绝的 Egress Policy，并至少接通一种主机事件源、网络数据源、业务日志和外部 LLM Gateway。
5. **生产验收**：进行并发队伍接入、故障注入、长时间稳定性、资源回收、安全绕过和数据完整性测试。

近期里程碑不是立即扩大规模，而是先完整跑通一次 **2 队伍 × 2 赛题 × 4 套独占 Sandbox** 的真实试赛。通过后，再依据资源消耗、初始化耗时、失败率、队列积压和审计完整度决定扩容与多宿主机演进。

## 八、汇报结论

CyberField 已经从概念设计进入可运行阶段：单机环境创建、初始化、持久任务、真实 WireGuard 接入、跨 Sandbox 隔离、重启恢复和资源回收均已打通。

下一阶段的重点不是继续堆叠底层功能，而是把这些通用能力组织成完整的 Competition 生命周期，落地两套正式赛题，并补齐出口策略和多维行为审计。完成 2 队伍试赛后，我们将获得第一组可用于评估稳定性、安全性和扩展能力的真实运行数据。
