# Firecracker worker E2E

用 Firecracker VM 充当独立 worker 宿主，在真实的两个 worker 上验收多节点全流程：建赛与队伍、导入题目、开赛、接入、解题与 A 榜、B 榜扣分、观测读取与导出、reset、归档和清理。

## 完成条件

一次串行执行的真实双 worker 运行，其证据通过 `tests/e2e/suites/multihost_acceptance.py` 的 `assess`，清理后无残留进程、TAP 或磁盘。清单中的每一项都要由真实运行给出 `passed`，包括 `observation_read`、`export_integrity` 和 `b_deduction`。Fake provider 单测、静态内核检查和预检都不算验收。

## 步骤与状态

每步一个 PR，目标分支都是 `dev`；前一步合入后再提交下一步。

| 步骤 | 内容 | 状态 | PR |
| --- | --- | --- | --- |
| 0 底座 | 真实 Firecracker provider、guest 模板、worker 内核、静态核查 | 完成，单 guest 实测通过 | #47 |
| 1 Sysbox 跨机信任 | 一套 Sysbox 信任多台 worker 的 host 公钥，worker 只运行 host-supervisor 与 agent | **已被步骤 6 取代并移除** | 曾合入 `dev` |
| 2 控制面接线 | 按 worker 配置接入网关与子网库存 | 完成；放置的来源在步骤 6 改为 sysfield 自己的记录 | 已合入 `dev` |
| 3 worker readiness 套件 | 仓库内套件 `make e2e-multihost`：每个 worker 的就绪检查，以及一场比赛在 worker 上的放置、接入、观测归属和清理 | 完成 | 已合入 `dev` |
| 4 观测读取与导出 | worker 只读观测服务与观测消费者、控制面 `gateway` 的联合读取与写入口 | 完成 | 已合入 `dev` |
| 6a 验证与复现 | 每个 worker 一套独立 Sysbox 是否可行；复现“执行中的 apply 被杀后重置卡住” | 完成，见下 | 本分支 |
| 6b 清单与放置 | sysfield 的 worker 清单、放置决定与记录、按拓扑路由到所在 worker | 完成 | 本分支 |
| 6c worker 栈与安装 | worker 栈带自己的 Sysbox；移除跨机密钥交换；控制面不再运行 Sysbox | 完成，双 worker 真实运行通过 | 本分支 |
| 6d 不再支持跨 worker 分片 | 导入时拒绝分片赛题；清理只认所属宿主的回执 | 完成（单元测试；含此改动的真实运行因步骤 7 的问题未通过，见下） | 本分支 |
| 6e 管理端可见性 | 管理端显示拓扑、所在 worker 和运行日志状态 | 接口 `GET /v1/assignments/{id}/runtime` 完成；页面未做 | 本分支 |
| 7 Sysbox 宿主内生命周期 | 中断的执行可收尾、destroy 幂等、本机 `status` | 设计草案待评审，在 Sysbox 仓库 | |
| 5 双 worker 全流程验收 | 见完成条件；加入“重置卡住后恢复”的用例 | 未开始 | |

本任务不做：自动迁移环境、按 CPU 与内存的跨 worker 调度（准入仍由各 worker 的 Sysbox 负责）、worker 安装镜像。

已知缺口：

- 已归档比赛的取证包（`archivedexport`）和管理端的观测健康仍只认控制面本机归档；在线查询与导出已经可以跨 worker。

## 测试布局

- 控制面层（无 profile 的服务）用 docker compose 运行在宿主上，不需要 root，不运行 Sysbox。
- 两个 worker 各是一台 guest，各带一套完整的 Sysbox（`sysbox-postgres`、`sysbox-api`、`sysbox-host`、`sysbox-agent`），外加 `access`、`resource-exporter`、`tetragon`、`observation-consumer`、`observation-reader`。worker 之间、worker 与控制面之间不共享任何 Sysbox 状态或密钥；sysfield-match 数据库凭据和 `SYSFIELD_MASTER_KEY` 不在 worker 上。
- 参赛者客户端是 worker guest 内的一个网络命名空间。
- 管理网络是运维预先创建的桥和两个 TAP（`deploy/test/worker-vm/prepare-network.py`），guest 不设默认路由。运行期不需要 sudo。

限制与未验证项：

- worker guest 内没有 KVM，验收只能用 Docker 赛题。
- 管理桥上的连通性已用两台 guest 实测：guest 访问宿主容器发布在桥地址上的端口，宿主容器访问 guest（guest 看到的源地址是桥地址），guest 之间的 TCP 与 UDP。
- 宿主是共享机器，有其他项目的容器，也出现过其他用户的 Firecracker VM。guest 内的 Docker、防火墙和内核探针与宿主隔离，但控制面容器在宿主上。这是否满足“空闲隔离宿主”由维护者判断；对时序敏感的压力与容量验收不在本任务内。

## 每个 worker 一套独立 Sysbox（步骤 6）

**决定。** Sysbox 只管拓扑，并且一套 Sysbox 只管它所在的那台宿主；分布式调度放在 sysfield。步骤 1 建立的“一套 Sysbox 管多台 worker”因此被取代：跨机密钥交换、worker 角色的初始化分支和 `SYSBOX_WORKER_AGENT_IDS` 都已移除。运维说明见[多宿主运行](../distributed-runtime.md#worker-宿主)。

**6a 验证（运行 `e2e-worker-f6e8dad05b1f`，临时脚本驱动）。**

- 两台 guest 用仓库现有的单机初始化步骤各自装起一套 Sysbox，没有交换任何密钥。两边使用同一个 Agent ID、同一个拓扑名、同一个 Run ID 和同一个环境地址，互不影响；同一份赛题在两边得到同一个内容摘要。
- 在其中一台上复现了重置卡住的链路，请求序列与 sysfield 实际发出的一致：apply 提交 1 秒后杀掉 host-supervisor；apply 保持 `running` 到租约到期（20 分钟）后变为 `failed / lease_expired`，但它的执行授权仍是 `active`；随后的 destroy 被接受，10 毫秒后在申请执行授权时得到 `409 Conflict`，再等 30 分钟租约到期后 `failed`；3 个资源仍在。这与线上现象一致。
- 现有出口全部无效：`remote/observe` 只读；`remote/recover` 执行成功但不改变任何状态；再次 destroy 同样 409；host-fence 报 `Agent is not enrolled as a disposable fencing target`；再重启一次 host-supervisor 也不收尾。
- 卡住的拓扑不影响同一台 worker 上的其他拓扑，也不影响另一台 worker。
- 完整时间线和处置设计在 Sysbox 仓库的 `docs/design/host-local-lifecycle.md`（步骤 7）。sysfield 一侧的对应现象来自代码核对，没有单独跑：清理行在观察到 Run 失败后进入 `failed`，此后只返回 `requires operator recovery`，`running` 的重置没有超时。

**6b 清单与放置。** `SYSFIELD_SYSBOX_WORKERS_JSON` 登记 worker；每个拓扑第一次 apply 之前由 sysfield 选定 worker 并写入 `runtime_placements`，之后该拓扑的所有操作只发往这个 worker。不配置清单时，原来那一套 Sysbox 是唯一的 worker `local`，已有部署不变。代码：`core/placement`（策略）、`app/placement`、`adapter/postgres/runtime_placement.go`、`adapter/sysbox/fleet.go`。

**6c worker 栈与安装。** worker 栈加入 `sysbox-postgres` 与 `sysbox-api`，API 只发布在管理地址上。基础栈里 Sysbox 的四个服务都归入 `access` 层，环境全部在 worker 上的控制面不运行 Sysbox。真实运行 `e2e-worker-3c7cfcc0600c`（两个 worker，四个环境，每个 worker 两个）全部通过，用时约 6 分钟，包括观测读取与导出。其中一个环境的首次 apply 因 host-supervisor 的授权核对超时而失败，控制面清理后以新一代重建并留在原 worker 上；这是 Sysbox 在小规格 guest 上的时序问题，前几次运行也出现过，已记入步骤 7 的未决问题。

**套件目前不稳定，原因就是步骤 7 要解决的问题。** 6c 之后从干净检出再跑一次（运行日志 `e2e-multihost-5.log`），worker 就绪检查通过，比赛用例失败：worker-a 上两个环境的首次 apply 正在创建网络时，host-supervisor 每秒一次的授权核对超时（`run authorization watchdog: context deadline`），它取消了在途的 Docker 调用，动作结局变为不确定。此后与 6a 的复现完全一致：apply 到期失败，接手清理的 destroy 在申请执行授权时被拒，环境一直不能就绪，用例在 10 分钟后超时。worker-b 上的两个环境正常。这说明触发条件不需要 host-supervisor 崩溃，本机 Sysbox API 短暂变慢就够了；2 vCPU 的 guest 同时跑 API、状态库和两个并发 apply 时容易出现。此前通过的几次运行里同样的超时也出现过，只是恰好落在可以干净失败的时刻。在步骤 7 完成之前，这个套件可能因此失败。

**6d 不再支持跨 worker 分片。** 含 `distributed.sysbox.json` 的赛题在导入时被拒绝；销毁完成只认所属宿主的清理回执，协调者 Run 不被接受。仓库自带的赛题都不使用分片。Sysbox 一侧的分片与跨机代码是否移除另行决定。

## readiness 套件（步骤 3）

`make e2e-multihost` 读取私有的 lab 描述（制品摘要、管理桥、每个 worker 的地址与 TAP），启动 guest，按[多宿主运行](../distributed-runtime.md#worker-宿主)的运维步骤加入 worker，然后运行两个测试：

- 每个 worker 就绪：是独立的 KVM guest 而不是容器；根盘和观测盘各写入 1 GiB 并清空页缓存后内核无故障；worker 栈的九个服务在运行；agent 在线且宿主签名的库存被接受；控制面能读到它的子网库存和网关健康；观测源就绪。
- 一场比赛运行在 worker 上：队伍数等于各 worker 的 vCPU 总数，使每个 worker 都承载环境；环境容器只出现在 Sysbox 报告的 worker 上；每队的接入包指向该 worker 的网关，握手后访问自己的环境成功、访问另一队的环境失败；每个环境的事件只提交到所在 worker 的归档；归档后现有的五项清理不变量成立，worker 上没有残留的环境容器和网络。

真实运行 `e2e-worker-18e9a7d9f511`（两个 worker，四个环境）全部通过，用时约 5 分钟，以非 root 用户执行。运行目录中的 `evidence.json` 按 worker 记录了 `multihost_acceptance.py` 清单里的八项检查。观测读取与导出在步骤 4 加入同一套件；其余平台侧清单项（flag、A/B 榜、reset）在步骤 5 加入。

套件用 `scripts/worker_bundle.py` 生成的 worker 包部署 guest，包内只有初始化工具、worker 栈和配置，worker 不再需要仓库 checkout。

## E2E 分层

真实套件沿用 `tests/e2e/harness/` 的 API、等待、报告和清理能力。

```text
tests/e2e/infrastructure/
  workers.py           provider 无关的 worker 规格与归属安全的生命周期
  firecracker.py       FirecrackerProvider：每个 worker 一个运行目录和归属记录
  firecracker_host.py  宿主适配：进程启动与识别、TAP 检查、guest 磁盘构建
  kernel.py            内核配置与 tracing policy hook 的静态核查
  guest.py             固定 host key 的 guest 命令通道
  lab.py               lab 描述的加载与核验，guest 的启动与销毁
tests/e2e/harness/
  multihost.py         控制面加远端 worker 的布局
tests/e2e/suites/
  multihost.py             双 worker 套件入口
  multihost_acceptance.py  验收证据的完整性检查
tests/e2e/test_multihost.py  真实套件
deploy/test/worker-vm/     guest 模板、内核和管理网络的构建定义
```

`WorkerProvider` 只有 `provision/inspect/destroy`，物理机 provider 将来实现同一接口。约束：

- provider 只停止和删除记录在本次运行目录 `owner.json` 里、由它自己创建的资源。进程归属由 PID、内核启动时间和命令行中的配置路径共同确认，经 pidfd 发信号。
- TAP 和桥属于运维，只检查，不创建也不删除。
- 每台 guest 的根盘是模板的私有副本，写入独立的 hostname、machine-id、SSH host key 和本次运行的管理公钥；观测盘是独立的带卷标文件系统。
- `WorkerCluster` 按反向顺序回收，清理失败不覆盖原始异常，失败的资源保留以便重试；归属不匹配时拒绝删除。
- 多宿主套件要求恰好两个 worker，不能用同一宿主上的两个 agent 冒充。

## 制品

制品不进仓库，由 `deploy/test/worker-vm` 的脚本构建，以摘要标识。

| 制品 | 来源 | SHA-256 |
| --- | --- | --- |
| guest 模板 r5 | `Dockerfile` 加 `assemble-rootfs.sh` | `301a09adaf07185f00aca6e3d1a1332930c6c1cabee98dee509b898cabd1f98c` |
| 内核 6.1.190 `vmlinux` | `build-kernel.sh`，源码包摘要 `8aa50daca0412a3d0a61a87af3744f39773d40b3132635fb7bc9be652cdb7b0c` | `a71b70a579d33bebdfe25dc89f956ee94c888ed502bb3dc8b8fcf17528a83428` |

APT 源不是固定快照，模板不可位级复现。内核源码按 kernel.org 的 `sha256sums.asc` 核对摘要，没有做 OpenPGP 签名验证。Firecracker 对 6.1 的官方 guest 支持范围尚未对照其文档核对。

### 内核版本的依据

| 版本 | 结果 |
| --- | --- |
| 5.10.245 | 不可用。缺 raw 表，Docker 29 无法在默认桥上运行容器；缺 `SECURITY_PATH` 等选项，固定版 Tetragon 拒绝整份策略；策略中的 `security_create_user_ns` 与 `sys_mount_setattr` 分别自 6.1 和 5.12 才存在，配置补不上 |
| 6.1.191、6.1.192 | 不可用。`ext4_mb_load_buddy_gfp` 改用 folio 接口后以 `IS_ERR` 判断失败，而 6.1 的 `__filemap_get_folio` 未命中时返回 `NULL`；buddy 页被回收后分配即空指针解引用。向 guest 加载 636 MB 镜像时实际触发，文件系统挂起 |
| 6.1.190 | 采用。上述 ext4 改动之前的最后一个版本，策略需要的 hook 都在 |

放宽 tracing policy 会改变规范观测内容，不作为选项。`kernel.py` 核查必需选项，并按 `System.map` 核对固定策略的每个 kprobe 目标；`build-kernel.sh` 在产出前强制执行。ext4 这类缺陷静态核查发现不了，所以 readiness 套件必须包含写入压力检查。

## 已验证与未验证

单台 guest（模板 r2，内核 6.1.190，2 vCPU / 4 GiB）上通过，内核故障为 0。模板 r4 上只重新确认了启动、登录和无失败 unit：

- 启动、严格 host key 校验登录、观测盘按卷标挂载、无失败 unit。
- 写入压力：加载 636 MB 镜像；根盘三轮共写 9216 MiB，每轮同步并清空页缓存；观测盘写 1.5 GiB。
- 默认桥上运行容器，自定义网络内容器互访。
- WireGuard 接口；`sysfield-access` 用到的 comment、multiport、mark 匹配；用 Sysbox 镜像内的 `nft` 建立并删除 ip 表的 NAT 与 conntrack 规则。
- 固定版 Tetragon 加载固定策略并报告 `ready=true`；带 `sysbox.topology` 标签的容器的事件提交到规范归档，无标签容器没有归档目录。
- guest 重启后 Firecracker 自行退出；provider 销毁后磁盘删除、TAP 空闲。

这些是底座阶段的单 guest 检查，由临时脚本驱动。apply、库存端点、WireGuard 握手、来自 Sysbox 拓扑的归属事件和资源清理证据此后都已由 `make e2e-multihost` 在两个 worker 上验证。

仍未验证：flag 提交、A/B 榜、reset、接入撤销等比赛流程（步骤 5），以及时序敏感的压力与容量。

## 观测读取与导出（步骤 4）

每个 worker 的 Tetragon 仍是本机 `campaigns/observations` 的唯一 writer，证据留在产生它的 worker，不回传控制面集中存储。运维视角的说明在[跨 worker 观测](../distributed-runtime.md#跨-worker-观测)，这里记录取舍。

- **链路令牌而不是签名读取授权**：原设计是控制面签发绑定 assignment、generation、nonce 的短期授权，worker 持公钥验证。实现改为每个 worker 一个只与它共享的链路令牌：worker 读端不做任何业务判断，授权全部留在控制面 `gateway` 已有的代码路径里；令牌只在管理网络上出现，泄露的后果限于读到该 worker 的归档，与签名方案中泄露 issuer 私钥的后果相当。少一套密钥和一个验证器，边界反而更清楚。
- **联合读取而不是按 placement 代理**：持有者靠询问找到（先本机，再按名顺序问各 worker，记住上次持有者），不读 placement 记录。环境销毁后 placement 消失，归档还在，取证仍要能读。worker 不可达是 `ErrUnavailable`，不是未采集。
- **消费者在 worker，Loki 在控制面**：`observation-consumer` 需要紧挨着归档读已提交前缀，所以放在每个 worker；Loki 是在线视图，集中一份。worker 没有观测服务身份，它经 `gateway` 的 `/internal/observation-ingest` 用链路令牌登记引用和推送事件，`gateway` 用自己的仓储调用 `RegisterObservation` 推导租户，再把推送转给 Loki。写入口与用户路由分开，用户路由仍只读。
- **新进程 `sysfield-observation-reader`**：复用 `observationexport` 的归档 reader 与 `observationlink` 的 NDJSON 流服务，以 `0:10001` 加 `cap_drop ALL` 只读运行。协议是逐条记录帧加 `end: complete|more`，续传绑定快照与 segment、字节偏移；流中途出错时断开连接，不返回正常的 `end`。
- **代码位置**：`internal/adapter/observationlink`（协议、服务端、客户端、worker 配置解析），`internal/app/observationexport/federated.go`（联合 reader），`cmd/sysfield-gateway/ingest.go`（写入口），`cmd/sysfield-observation-consumer/credential.go`（服务身份或链路令牌二选一），`cmd/sysfield-observation-reader`。

套件在步骤 3 的归属检查之后加入：控制面本机没有任何归档；`export_integrity` 用管理员导出快照，与归档所在 worker 上的事件 ID 逐一对照；`observation_read` 经 `gateway` 的查询接口读到该环境的事件。

真实运行 `e2e-worker-d1d6f1067b34`（两个 worker，四个环境）全部通过，用时约 5 分钟：控制面本机没有归档，四个环境的导出都来自所在 worker 的只读服务且与归档逐条一致，在线视图经 worker 消费者和控制面写入口读到每个环境的事件，归档后 worker 上无残留。此前一次运行里，worker-b 的首次 apply 因 host-supervisor 到 Sysbox API 的 authority check 超时而失败，控制面按既有契约清理后以 generation 1 重建；套件因此改为按 assignment 当前 generation 导出，并把每个环境的 worker 与 generation 记入 `evidence.json`。

未做：已归档比赛的取证包仍只读本机；管理端观测健康不按 worker 展示；链路令牌轮换要先停用该 worker 的 observe profile。

容易混淆的两样东西都不是这里的读取机制：`RemoteEvidenceStore` 是 ROADMAP 中远端保全的端口；Sysbox 的 `/v1/agents/{agent}/observations` 是宿主资源库存上报。
