# 运行架构：sysfield 与 Sysbox

本文是环境运行这一部分的目标架构：两个系统各自负责什么、之间交换什么、各自内部怎样组织。它描述的是要达到的形态；哪些已经实现、哪些还没有、按什么顺序做，见[实施计划](runtime-implementation.md)。验收环境见[E2E 测试地图](../../tests/e2e/README.md#多宿主)。

## 1. 原则

1. **意图与事实分属两方。** sysfield 决定哪个环境应该存在；宿主上的 Sysbox 回答它现在是什么状态。任何一方都不替另一方保存或推断。
2. **交换状态，不交换结局。** 一次操作的结局可能永远未知，拓扑的状态永远可以再看一眼。后续操作的前提只能是状态。
3. **一个拓扑只属于一台宿主，一台宿主只有一套 Sysbox。** 跨宿主的事只发生在 sysfield。
4. **对象自带身份。** 宿主上的每个对象都带操作身份；每条持久记录的键都是不会被重用的标识，即操作身份或所指对象的生命期标识。名称、PID、inode 这类会被重用的标识只用来定位。
5. **失败是正常状态，每个状态都有出口。** 不允许存在“既不成功、也不能重试、也不能清理”的状态。
6. **释放由观察证明。** 执行器已停，并且按身份清点为空。
7. **影响范围是一个拓扑。** 一个环境的故障不冻结宿主，也不影响别的环境。

## 2. 总览

```
控制面（一台）                          不运行 Sysbox
  sysfield-match   比赛、判定、放置、运行日志、重置
  gateway          观测读取与导出的授权入口
  PostgreSQL       比赛数据、放置记录、运行日志
        │ 管理网络；按 worker 名寻址
        ├───────────────────────────────┐
        ▼                               ▼
  worker-01                         worker-02
  Sysbox：状态库、API、              （相同，互不共享
          host-supervisor、agent      任何状态或密钥）
  access            WireGuard 接入网关
  resource-exporter 本机已占用网段
  tetragon          本机观测归档的唯一 writer
  observation-consumer / observation-reader
```

单机部署是同一形态：不配置 worker 清单时，本机那一套 Sysbox 是唯一的 worker，名为 `local`。

## 3. 职责边界

| | sysfield | Sysbox |
| --- | --- | --- |
| 知道 | 比赛、队伍、Assignment、代、flag、网段、接入、成绩 | 拓扑、资源、宿主对象；不知道比赛 |
| 决定 | 环境是否应该存在、放在哪个 worker、失败后重建还是保留、何时释放名额与地址 | 怎样把一个拓扑建出来、删干净；能否证明已释放 |
| 记录 | 放置记录、运行日志、重置请求、接入租约 | 拓扑状态、动作日志、执行记录、清理回执 |
| 不做 | 不推断宿主上的事实；不直接操作 Docker 或 VM | 不选择宿主；不保存敏感输入；不解释拓扑名的含义 |

## 4. 两边的契约

sysfield 直接调用每个 worker 自己的 Sysbox API，没有中间层。全部调用：

| 调用 | 用途 | 语义 |
| --- | --- | --- |
| 发布修订 | 导入赛题 | 内容寻址；每个 worker 都发布，摘要必须一致 |
| Apply（带幂等键） | 让拓扑存在 | 失败即结束。失败后再次 Apply，只有先前的效果已经落地、只差记录时才会继续，否则被拒绝并指明先 Destroy |
| Destroy（带幂等键） | 让拓扑不存在 | 没有执行器在运行就接受；幂等；完成时给出清理回执 |
| Run 查询 | 跟踪自己提交的那次执行 | 只用于进度，不是后续操作的前提 |
| 拓扑查询、cleanup-inspection | 读事实 | 阶段、失败原因、资源、清点、当前允许的操作；清理回执绑定拓扑 UID 与状态序号 |
| 元数据删除 | 确认释放后收尾 | 由 Sysbox 原子检查 |
| 能力检查 | 启动与放置前 | 每个 worker 都必须满足 |

sysfield 发给 Sysbox 的只有：拓扑名、修订摘要、输入（网段序号与敏感值）、截止时间、幂等键。Sysbox 不持久化输入。

两边对接的键：sysfield 用拓扑名和 worker 名；Sysbox 用拓扑 UID 和状态序号。同名拓扑销毁后重建会得到新的 UID，所以任何证据都必须绑定 UID，不能只凭名称。

## 5. Sysbox

### 5.1 进程与分层

| 层 | 包 | 进程 |
| --- | --- | --- |
| API 与控制记录 | `api`、`controlplane`、`controlstore`、`workspace`、`eventstream` | API |
| 投递 | `agent`、`agentexec` | 无特权的 agent |
| 宿主执行与安全账本 | `hostsupervisor`、`effectgate`、`hostexec`、`persistence` | 有特权的 host-supervisor |
| 收敛引擎 | `runtime`、`graph`、`model`、`config`、`artifact` | host-supervisor |
| 状态 | `state` | — |
| Provider SPI | `substrate`、`driver` | — |
| Provider | `provider/docker`、`firecracker`、`libvirt`、`network` | host-supervisor |
| guest 接入 | `transport`、`guesttask`、`taskprotocol`、`vsockrpc` | host-supervisor 与 guest |

agent 与 host-supervisor 的分离是权限边界，不是网络边界：agent 不持有数据库凭据、provider socket 或签名密钥，它在同机部署下仍然有意义。

### 5.2 一次 Apply 留下的记录

| 记录 | 位置 | 作用 |
| --- | --- | --- |
| Run | API 的状态库 | 一次执行的进度；同一拓扑同时只有一个活动的 Run |
| 执行授权 | API 的授权账本 | 允许宿主为这个 Run 调用 provider |
| 宿主账本 | host-supervisor 的本机文件 | 这次执行已预约、已开始、已结束 |
| 动作日志 | 拓扑的生命周期记录 | 每个资源动作先写意图，再执行，再写结果 |
| 状态 | 拓扑的生命周期记录 | 已确认的资源、身份和序号 |

这五样都保留。目标是让它们从属于拓扑的状态：执行一旦结束，Run、授权和宿主账本同时关闭，之后能做什么只看拓扑的阶段。

### 5.3 拓扑的状态

```
absent ──Apply──▶ converging ──▶ ready
                      │ 执行器以任何方式结束而未成功
                      ▼
                   failed ──Destroy──▶ removing ──▶ absent（带回执）
```

- `failed` 带原因：`error`（执行器返回失败，包括被取消）或 `lost`（执行器随进程消失）。
- `failed` 的出路是 Destroy。这是 sysfield 的做法，不是 Sysbox 强制的规则：Sysbox 只拒绝它无法安全继续的 Apply（先前动作的结局未知），并在错误信息里指明先 Destroy；先前的效果已经落地、只差记录时，再次 Apply 会补上记录并继续。sysfield 在 Apply 失败后一律换代重建，不在失败的拓扑上继续。动作没有成功的资源标记为 `tainted`，仅作记录。
- `ready` 可以直接 Destroy。节点级操作（Reset、暂停、恢复、修复、快照）只在 `ready` 上接受。
- `converging` 和 `removing` 有执行器在运行，要等它结束或取消它。

### 5.4 规则

1. **执行结束即关闭。** 执行器返回失败，或 host-supervisor 重启后确认执行器已不在（它拿到了该 Run 的执行器锁），都把 Run 记为失败、关闭执行授权、关闭宿主账本。证据是“执行器已停、子任务已停”，不要求知道它做了什么。
2. **核对超时不等于撤销。** 执行中的授权核对只在得到明确拒绝时取消执行。
3. **持久记录的键不会被重用。** 用操作身份，或所指对象的生命期标识（例如网络命名空间的 cookie），不用 inode、PID 或名称。
4. **Destroy 自己看清现状再删。**
   - 先处置前一次执行留下的未结算动作：按身份去找它的对象，找到就纳入删除范围，找不到就记为不存在；
   - 删除范围是状态里记录的资源，加上按拓扑 UID 在 provider 中清点到的对象；
   - 删除后再清点一次，为空才出具清理回执。
   它不依赖前一次执行的结局，也不要求 provider 证明在途调用已经停止：执行器已停之后才落地的对象仍带着这个拓扑的身份，只可能是垃圾，在下一次拓扑查询的清点里可见。
5. **拓扑查询说明能做什么。** 返回阶段、失败原因、`tainted` 的资源、清点到的对象，以及当前允许的操作和原因码。

### 5.5 对 Provider 的要求

每个 provider 必须满足三条，前两条已经是 SPI 的现状：

- 创建的每个对象都带操作身份（owner、topology、resource UID、generation）；
- 能从身份找到对象，“找不到”与“查询失败”可以区分；
- **能按拓扑 UID 清点自己的全部对象**。

| 资源 | 宿主上的对象 | 身份所在 |
| --- | --- | --- |
| node、router（Docker） | 容器 | 标签 |
| node（Firecracker） | 以身份命名的目录、jail cgroup、VMM 进程 | 目录路径与 manifest |
| node（libvirt） | 域、目录与磁盘 | 域 XML 的 metadata、目录内记录 |
| network（NAT） | Docker 网络、出口规则 | 标签 |
| network（隔离） | netns、网桥、veth | 所有权清单文件、链路别名 |
| firewall、ssh_access | 节点 netns 或 guest 内的规则与文件 | 随节点存在与消失 |
| image、kernel | 共享缓存里的文件 | 按内容寻址；跨拓扑共享，不随拓扑删除 |

VM 进程不随 host-supervisor 退出。Firecracker 的销毁以 jail 的 cgroup 为准，cgroup 为空即没有残留进程；libvirt 的域按 metadata 找到后销毁并删除目录。

### 5.6 在宿主上排查与应急

- `sysbox status <拓扑>` 只读，内容与拓扑查询相同。
- 应急清理是对本机 API 发起同一个 Destroy。不直接删除 provider 对象。
- 执行器挂住不返回时重启 host-supervisor，按规则 1 自动关闭。

这是排查和应急手段，不为它增加接口或契约。

### 5.7 不使用的部分

多 agent 调度与放置选择、拓扑分片与 overlay、host-fence、所有权转移、remote observe/recover、多 API 共享状态库，在这种部署下不被使用。它们是否从 Sysbox 中移除不属于本架构。

## 6. sysfield

### 6.1 分层

| 层 | 负责 | 与运行相关的包 |
| --- | --- | --- |
| core | 纯判定，无 I/O | `campaign`（期望与观察、`Decide`）、`placement`（选择 worker）、`access`、`scenario` |
| app | 用例与窄端口 | `reconcile`（收敛循环、运行日志的执行器）、`placement`、`reset`、`activate`、`environmentcontrol`、`lifecycle`、`access`、`publish`、`coordination` |
| adapter | 协议与存储 | `sysbox`（每个 worker 一个客户端，`Fleet` 按放置路由）、`postgres`（运行日志、放置、重置、租约）、`wireguard`、`subnetinventory`、`observationlink` |
| cmd | 装配 | `sysfield-match` |

Sysbox 特有的用词只出现在 `adapter/sysbox`。core 和 app 使用自己的词：worker、拓扑、运行修订、执行引用、阶段；`tests/architecture/vocabulary_test.go` 会拒绝 core 与 app 标识符里再出现 `Sysbox` 或 `AgentID`。赛题包的 `sysbox/` 目录与持久化列名属于格式边界，保留原拼写。

### 6.2 worker 与放置

- **清单**：worker 名对应它的 Sysbox 地址与令牌，可带环境数上限和“不再放置”标记。接入网关、子网库存、观测链路的配置使用同一个 worker 名。
- **放置**：每个拓扑第一次 Apply 之前选定 worker 并写入放置记录，之后不更改。同一 Assignment 的上一代所在 worker 仍可用时留在原处，否则选负载最低的。
- **负载**：已放置而运行日志尚未证明释放的拓扑。
- **路由**：对一个拓扑的任何调用只发往它的 worker。没有记录时不猜：多个 worker 下是错误；只有每个 worker 都说不存在，才认定不存在。
- **没有可选 worker**：不发出任何请求，等待并重试，运行日志说明原因。

### 6.3 运行日志

运行日志是 sysfield 对“我要这个拓扑达到什么状态”的持久记录，每行一个意图：apply、suspend、rebuild、archive。

- **提交前固定**：修订、输入摘要、幂等键、截止时间、worker。结果不明时用同一个键、同一份内容、发往同一个 worker。
- **完成的依据是观察到的状态。** 释放的依据是 cleanup-inspection：没有活动操作、没有未结算动作、当前回执与拓扑 UID 和状态序号一致。这份证据绑定状态，不绑定是哪一次执行触发的。
- **没有死路。**
  - 释放的执行失败后，每轮重新检查：已经释放就完成；否则以新的意图修订重新提交。
  - Apply 被拒为内容冲突时，视同已核实的失败，由下一个意图接手清理。
  - 等待 worker、等待 provider 都是带原因的重试，不是终态。

### 6.4 环境的生命周期

`Decide` 根据期望与观察给出动作：创建、等待、判为就绪、判为失败、重建、暂停。

- **Apply 失败之后**：还没到就绪期限且重建预算未用完时，自动换新一代重建，旧拓扑随之销毁；否则判为最终失败。重置也消耗重建预算。
- **最终失败的环境保留现场。** 它的拓扑留在 worker 上，直到重置、切题挤占、管理员暂停或归档、赛题下线，或比赛窗口结束自动归档。
- **销毁拓扑的途径**只有这些，全部经运行日志，全部等到释放被证明才继续。

Sysbox 及时报告失败是自动重建能起作用的前提：失败报告得越晚，越可能已经过了就绪期限。

### 6.5 重置

重置是换代：停用旧一代并撤销接入，释放旧拓扑，然后新一代拿新的拓扑名、新的 flag、新的网段，重新放置和 Apply。新一代必须等旧一代的释放被证明、接入 peer 全部注销之后才开始。sysfield 不使用 Sysbox 的节点级 Reset。

### 6.6 接入、网段与观测

- **接入**：每个 worker 一个接入网关。发放接入包时按放置记录选择网关；租约记住它的网关，撤销时用原网关。
- **网段**：全局一个池。分配前汇总每个 worker 上 Docker 实际占用的网段并排除，任一来源不可用就不分配。这是对现实的观察，不依赖回执。
- **观测**：归档留在产生它的 worker。gateway 授权之后向各 worker 的只读服务读取；worker 的消费者经 gateway 的写入口登记引用并推送在线视图。

### 6.7 给人看的状态

- **管理员**：每个环境的每一代显示拓扑名、所在 worker、最新一条运行日志和诊断。诊断回答“在等什么”：进行中、等待 worker、等待清理、需要处理、已完成。
- **选手**：显示环境的阶段；失败时显示失败原因，以及是会自动重试还是需要申请重置。重置中显示当前步骤。

## 7. 关键流程

**建环境。** 选手激活 → sysfield 写 apply 意图并固定内容 → 选定 worker 并记录 → 向该 worker Apply → 观察到就绪 → 发放接入。

**Apply 失败。** worker 上的 Sysbox 立刻把拓扑置为 `failed` 并结束 Run → sysfield 观察到失败 → 未过期限且有预算则换代重建，旧拓扑 Destroy；否则判为最终失败，保留现场。

**重置。** 请求被受理 → 停用并撤销接入 → 对旧拓扑 Destroy → 回执与清点通过，删除元数据 → 换代、轮换 flag、分配新网段 → 放置并 Apply → 就绪。

**应急清理。** 管理员在运行视图里看到“需要处理”、拓扑名和 worker → 到该 worker 上 `sysbox status` → 对本机 API 发起 Destroy → sysfield 下一轮重新检查，看到已释放，继续推进。

## 8. 不变量

- 一个 sysfield-match 控制器；每台执行宿主一套完整的 Sysbox。
- 拓扑的 worker 在第一次 Apply 之前记录，之后不更改；不猜测放置。
- 结果不明的提交用同一个键、同一份内容、发往同一个 worker。
- 释放只由“执行器已停并且清点为空”的证据证明，证据绑定拓扑 UID 与状态序号；单独的 404 不算。
- 网段在确认释放并通过各 worker 的占用核对之后才复用。
- 运行日志里没有无出口的状态。
- Sysbox 不知道比赛；sysfield 不推断宿主上的事实。

## 9. 不做

- 环境在 worker 之间迁移；一个环境拆到多台宿主。
- 按 CPU 与内存的跨 worker 调度：这类准入由各 worker 的 Sysbox 负责。
- 失败后在原拓扑上重试：`tainted` 已按资源记录，需要时再放开。
- 接管标记、常驻清扫器、墓碑记录、新的签名产物。
- worker 脱离控制面独立创建环境。
