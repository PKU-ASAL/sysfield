# Firecracker worker E2E

用 Firecracker VM 充当独立 worker 宿主，在真实的两个 worker 上验收多节点全流程：建赛与队伍、导入题目、开赛、接入、解题与 A 榜、B 榜扣分、观测读取与导出、reset、归档和清理。

## 完成条件

一次串行执行的真实双 worker 运行，其证据通过 `tests/e2e/suites/multihost_acceptance.py` 的 `assess`，清理后无残留进程、TAP 或磁盘。清单中的每一项都要由真实运行给出 `passed`，包括 `observation_read`、`export_integrity` 和 `b_deduction`。Fake provider 单测、静态内核检查和预检都不算验收。

## 状态

| 部分 | 内容 | 状态 |
| --- | --- | --- |
| 底座 | 真实 Firecracker provider、guest 模板、worker 内核、静态核查 | 完成 |
| 套件 | `make e2e-multihost`：每个 worker 的就绪检查；一场比赛在 worker 上的放置、接入、观测归属、经控制面的观测读取与导出、清理 | 完成；用含 Sysbox #99 至 #104 的镜像重跑三次通过（2026-11-17），见[实施计划](runtime-implementation.md) |
| 全流程验收 | flag、A/B 榜、重置、接入撤销、归档与清理库存 | 完成：套件的第三个用例要求整次运行的证据通过 `assess` |
| 失败场景 | `make e2e-multihost-failures`：worker 上首次 Apply 失败后重建、应急销毁后控制面继续 | 完成，通过一次 |

架构与实施顺序不在本文：见[运行架构](runtime-architecture.md)与[实施计划](runtime-implementation.md)。

本任务不做：worker 安装镜像；时序敏感的压力与容量验收。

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

## 套件

`make e2e-multihost` 读取私有的 lab 描述（制品摘要、管理桥、每个 worker 的地址与 TAP），启动 guest，按[多宿主运行](../distributed-runtime.md#worker-宿主)的运维步骤加入 worker，然后运行两个测试：

- 每个 worker 就绪：是独立的 KVM guest 而不是容器；根盘和观测盘各写入 1 GiB 并清空页缓存后内核无故障；worker 栈的九个服务在运行；agent 在线且宿主签名的库存被接受；控制面能读到它的子网库存和网关健康；观测源就绪。
- 一场比赛运行在 worker 上：队伍数等于各 worker 的 vCPU 总数，使每个 worker 都承载环境；环境容器只出现在 Sysbox 报告的 worker 上；每队的接入包指向该 worker 的网关，握手后访问自己的环境成功、访问另一队的环境失败；每个 worker 上各有一队经隧道读出 flag 并提交，错误的、重复的、别队的 flag 不得分，A 榜只有解出的队有分；发布方凭据提交一条扣分指令后 B 榜对该队生效而 A 榜不变；每个环境的事件只提交到所在 worker 的归档，经控制面导出的内容与该归档一致；一支队伍自助重置后进入新一代，旧一代从所在 worker 上消失，旧接入包不再能握手，旧 flag 不得分且同一记分点不重复得分；归档后五项清理不变量成立，worker 上没有残留的环境网络。
- 这次运行被接受：`evidence.json` 里八项 worker 检查和十项平台检查全部为 `passed`。

最近一次通过的真实运行见[实施计划](runtime-implementation.md)的实测一节；每次运行的 `evidence.json` 留在运行目录里，以非 root 用户执行，约 7 分钟。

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

仍未验证：flag 提交、A/B 榜、reset、接入撤销等比赛流程，以及时序敏感的压力与容量。
