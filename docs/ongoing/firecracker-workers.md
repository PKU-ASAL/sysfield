# Firecracker worker E2E

用 Firecracker VM 充当独立 worker 宿主，在真实的两个 worker 上验收多节点全流程：建赛与队伍、导入题目、开赛、接入、解题与 A 榜、B 榜扣分、观测读取与导出、reset、归档和清理。

## 完成条件

一次串行执行的真实双 worker 运行，其证据通过 `tests/e2e/suites/multihost_acceptance.py` 的 `assess`，清理后无残留进程、TAP 或磁盘。清单中的每一项都要由真实运行给出 `passed`，包括 `observation_read`、`export_integrity` 和 `b_deduction`。Fake provider 单测、静态内核检查和预检都不算验收。

## 步骤与状态

每步一个 PR，目标分支都是 `dev`；前一步合入后再提交下一步。

| 步骤 | 内容 | 状态 | PR |
| --- | --- | --- | --- |
| 0 底座 | 真实 Firecracker provider、guest 模板、worker 内核、静态核查 | 完成，单 guest 实测通过 | #47 |
| 1a 控制面登记 worker | Sysbox API 信任多个 worker 的 host 公钥：声明、导入公钥、更新已发布的 API 配置 | 完成，用真实 Sysbox 镜像和 API 验证，见[多宿主运行](../distributed-runtime.md#加入-worker-宿主) | 已合入 `dev` |
| 1b worker 侧安装 | worker 上生成 host 密钥、注册身份、启动 host-supervisor 与 agent | 完成，两台 guest 的 agent 在线且签名库存被接受 | 已合入 `dev` |
| 2 控制面接线 | 控制面层运行在宿主上并监听管理桥；Compose 传入 `SYSFIELD_GATEWAYS_JSON` 与 `SYSFIELD_SUBNET_INVENTORY_URLS`；worker 栈加入接入网关与库存 | 完成，四个环境分布在两个 worker 上，各队经所在 worker 的网关接入 | 已合入 `dev` |
| 3 worker readiness 套件 | 仓库内套件 `make e2e-multihost`：每个 worker 的就绪检查，以及一场比赛在 worker 上的放置、接入、观测归属和清理；worker 栈加入观测源 | 完成，双 worker 真实运行通过 | 分支 `feat/worker-e2e-readiness-suite` |
| 4 观测读取与导出 | worker 只读观测服务与观测消费者、控制面 `gateway` 的联合读取与写入口、套件加入 `observation_read` 与 `export_integrity` | 实现完成，双 worker 真实运行见下 | 分支 `feat/worker-e2e-observation-read` |
| 5 双 worker 全流程验收 | 见完成条件 | 未开始 | |

本任务不做：节点清单生成工具、worker 子命令、完整的控制面与 worker Compose 拆分。它们等出现第二个使用场景再做。

已知缺口：

- 已归档比赛的取证包（`archivedexport`）和管理端的观测健康仍只认控制面本机归档；在线查询与导出已经可以跨 worker。

## 测试布局

- 控制面层（无 profile 的服务）用 docker compose 运行在宿主上，不需要 root。
- 两个 worker 各是一台 guest，运行 `sysbox-host`、`sysbox-agent`、`access`、`resource-exporter`、`tetragon`、`observation-consumer`、`observation-reader`。worker 不持有 sysfield-match 数据库凭据、`SYSFIELD_MASTER_KEY` 或 Sysbox issuer 私钥；但按 Sysbox 的设计，它的 host-supervisor 直接读写 Sysbox 状态库，见[远端 worker 注册](#远端-worker-注册步骤-1)。
- 参赛者客户端是 worker guest 内的一个网络命名空间。
- 管理网络是运维预先创建的桥和两个 TAP（`deploy/test/worker-vm/prepare-network.py`），guest 不设默认路由。运行期不需要 sudo。

限制与未验证项：

- worker guest 内没有 KVM，验收只能用 Docker 赛题。
- 管理桥上的连通性已用两台 guest 实测：guest 访问宿主容器发布在桥地址上的端口，宿主容器访问 guest（guest 看到的源地址是桥地址），guest 之间的 TCP 与 UDP。
- 宿主是共享机器，有其他项目的容器，也出现过其他用户的 Firecracker VM。guest 内的 Docker、防火墙和内核探针与宿主隔离，但控制面容器在宿主上。这是否满足“空闲隔离宿主”由维护者判断；对时序敏感的压力与容量验收不在本任务内。

## 远端 worker 注册（步骤 1）

Sysbox 的现状决定了做法：

- 每个 worker 有自己的 host 密钥对，公钥路径写在 Sysbox API 配置里，只在启动时加载。
- worker 的 host-supervisor 直接连接 Sysbox 状态库。这是 Sysbox 有意的设计，相对单机部署是收紧，边界与部署约束见[多宿主运行](../distributed-runtime.md#信任边界)。
- `scripts/sysbox_setup.py` 原先只认识一个本机 agent，并把已发布的配置视为不可变。

**1a 控制面登记（完成）。** `SYSBOX_WORKER_AGENT_IDS` 声明 worker，`trust-worker` 导入公钥，`prepare` 更新 API 配置；不改动本机初始化的既有行为，未声明 worker 时生成的配置与此前逐字节相同。用真实 Sysbox 镜像验证过：给已初始化的实例追加 worker 后 API 正常启动；所列公钥缺失时 API 拒绝启动，`check` 报告同一状况。

**1b worker 侧安装（完成）。** 初始化工具增加 worker 角色：worker 自己生成 host 密钥，导入控制面的 issuer 公钥，注册自己的 agent 身份；不持有 issuer 私钥，不生成 API 配置。`SYSFIELD_NODE_ROLE=worker` 让仓库的 Compose 入口改用 `deploy/worker/compose.yaml`，其中的服务定义由测试逐字段核对与主 Compose 一致。操作步骤见[多宿主运行](../distributed-runtime.md#加入-worker-宿主)。

真实运行 `e2e-worker-2c22d30b40d1`（Sysbox API 与其数据库在宿主上，两台 guest 各为一个 worker）按文档步骤走通：控制面在缺公钥时扣住 API 配置；两个 worker 各自生成 host 密钥；控制面登记后 API 启动；两个 worker 注册并启动服务；两个 agent 在线，两份宿主签名的库存都被 API 接受；在 worker 上重复执行不重复注册。由临时脚本驱动，尚未写成仓库内套件。尚未在 worker 上执行过 apply。

这次运行暴露并修复了两个问题：

- 控制面原先在 worker 公钥到齐前不发布任何内容，而 worker 要先拿到 issuer 公钥，新部署会互相等待。现在只扣住 API 配置。
- guest 模板带着 `docker create` 留下的 `/.dockerenv`，systemd 因此把 guest 当作容器，根挂载不是共享的，host-supervisor 无法启动。组装时已排除该文件并核查。此前的模板 r2 有同样的缺陷。

套件需要注意：控制面的数据目录由容器以 root 创建，不用 root 运行套件时要用挂载该目录的容器来读取公钥和清理。

## 控制面接线（步骤 2）

真实运行 `e2e-worker-0a96672d07f5`：完整的控制面栈在宿主上（不启用 `access` profile），两台 guest 各运行 worker 栈，用现有 harness 的比赛流程驱动两场比赛、每场两队、每队一个单节点环境。

- 控制面读到两个 worker 的子网库存。
- 四个环境全部就绪，两个在 worker-a、两个在 worker-b。分布来自 Sysbox 的容量准入：每台 guest 2 个 vCPU，每个环境声明 1 个，先填满 worker-a 再用 worker-b。
- 每队接入包里的端点是其环境所在 worker 的网关，租约按该网关记录。
- 各队经 WireGuard 握手后访问自己的环境得到 HTTP 200，访问另一队的环境超时。

由临时脚本驱动，步骤 3 把它写进仓库。未验证：flag 提交、reset、归档与清理证据、worker 上的 Tetragon。

这次运行确定的事实和修复：

- **Sysbox 版本**：此前使用的镜像没有 placement 接口，接入包无法签发。改用从 Sysbox 仓库 `ddbed0be` 构建的镜像。
- **防火墙后端**：guest 的 Docker 之前固定用 legacy iptables，而 access 网关和 Sysbox 容器用 nft 后端；legacy 表里 Docker 的 FORWARD 默认丢弃拦掉了经网关进入环境的流量。模板改回发行版默认的 nft 后端，内核核查增加 `NFT_COMPAT`。
- **`resource-exporter` 的 worker 模式**：不配置控制面数据库时只提供本机子网库存。
- **镜像分发**：赛题节点声明了镜像仓库来源，由 worker 的 Docker 拉取。guest 没有外网，测试中预先载入。

## readiness 套件（步骤 3）

`make e2e-multihost` 读取私有的 lab 描述（制品摘要、管理桥、每个 worker 的地址与 TAP），启动 guest，按[多宿主运行](../distributed-runtime.md#加入-worker-宿主)的运维步骤加入 worker，然后运行两个测试：

- 每个 worker 就绪：是独立的 KVM guest 而不是容器；根盘和观测盘各写入 1 GiB 并清空页缓存后内核无故障；worker 栈的七个服务在运行；agent 在线且宿主签名的库存被接受；控制面能读到它的子网库存和网关健康；观测源就绪。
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

这些检查由临时脚本驱动，步骤 3 把它们写进仓库。标签是手工设置的，不是 Sysbox 创建的拓扑。

两台 guest 上的 Sysbox 注册已通过，见[远端 worker 注册](#远端-worker-注册步骤-1)。

未验证：在 worker 上执行 apply、库存端点、WireGuard 握手、来自 Sysbox 拓扑的归属事件、资源清理证据，以及全部比赛流程。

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
