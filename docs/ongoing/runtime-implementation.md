# 运行架构实施计划

[运行架构](runtime-architecture.md)描述目标形态。本文只记录：已经做到哪里、验证到什么程度、还剩什么。每项的设计取舍与过程在对应 PR 和 Git 历史里，不在这里重复。

## 1. 已完成

事故是：一次 Apply 中途失败后，它的执行授权不关闭，之后的 Destroy 一直被拒，环境的重置永远等不到结果。同一终态出现过三次（线上比赛、验收运行、人为杀掉 host-supervisor）。下面这些改动合在一起使它不再出现。

| 仓库 | 内容 | PR |
| --- | --- | --- |
| Sysbox | 策略证据以命名空间生命期为键，不随 inode 重用误关联 | #96 |
| Sysbox | 授权核对没有答复时不取消执行，最长到授权到期 | #101 |
| Sysbox | 失败的 Apply、失败的 Destroy 在执行器返回后立即关闭 Run | #99、#106 |
| Sysbox | Destroy 清点宿主上属于本拓扑的对象，删除状态里没有的，并处置其他 Run 留下的未结动作 | #102、#103 |
| Sysbox | Apply 因未结动作被拒时指明先 Destroy；不强制“失败的拓扑只接受 Destroy” | #104 |
| Sysbox | 被 Run 的取消打断的自检探测不算断言失败 | #107 |
| sysfield | 每个 worker 一套独立 Sysbox；控制面记录放置并按拓扑路由；拒绝跨宿主分片的赛题 | #49 |
| sysfield | 失败的释放按退避重试；worker 上已释放时直接继续；`blocked` 的 apply 按失败处理 | #52 |
| sysfield | 管理端“运行位置”与选手的失败说明 | #58、#59 |
| 两边 | 事故与失败场景的端到端套件（见下） | Sysbox #105；sysfield #55、#61、#62 |
| Sysbox | 命令行 `gc` 与 `gc plan` 不再自带清点：改读 provider 的 `OwnedInventory`，清点范围由 provider 声明的候选种类决定，每次扫描的覆盖面写进 preview 与计划 | #108 |
| sysfield | core 与 app 不再使用运行时的用词，执行宿主在自己的名称下表达 | #65 |
| Sysbox | 清扫路径带走网络旁证：DOCKER-USER 放行规则、托管网桥锚记录 | #109、#111 |
| Sysbox | 清点覆盖创建残留：未写 manifest 的运行目录、未完成的 libvirt 目录；隔离网络创建失败回滚，崩溃窗口明确拒绝 | #110、#112、#113 |
| Sysbox | 失败以类别表达（`retryable`/`terminal`/`unknown`/`needs_operator`）与有界诊断码；sysfield 持久化并据此决策 | #115；sysfield #70（迁移 039） |
| Sysbox | 单宿主简化：一个 API 一个 agent；跨宿主分片的服务与存储退役，旧账本保留可读 | #116–#118 |
| Sysbox | SysArmor 采集器安装与观测来源退出内置实现，归赛题场景所有 | #119 |
| Sysbox | 拓扑查询给出允许的操作、未结动作与最近清理回执；宿主上只读的 `sysbox status <拓扑>` | #120 |
| 两边 | 时间预算与卡住处置合同（超时归宿、诊断动作、人工收尾） | Sysbox #121；sysfield #72 |
| Sysbox | Destroy 处置未结 Reset 与不可能仍在运行的 Adopt；删除始终使用状态记录的代次 | #122 |
| Sysbox | 补测提交时授权拒绝；provider 子进程随 Run 取消，失败清理使用独立有界 context | #123 |

升级步骤与前提见[运维](../operations.md#升级到独立-sysbox-与失败收尾迁移-037038)。

## 2. 验证到什么程度

当前验收镜像由 Sysbox `62295506` 构建。`#115` 及之后的改动只由源码构建的套件验证；`e2e-multihost*` 还没有在包含这些改动的镜像上重跑。

| 套件 | 覆盖 | 结果 |
| --- | --- | --- |
| Sysbox `make test-incident-e2e` | API、Agent、host-supervisor 与真实 Docker 在一个进程内：Apply 中途失败、授权核对不应答、Apply 中重启 supervisor、Destroy 删不掉对象、Apply 在自检期间被取消、提交时授权拒绝 | 前五幕在 `62295506` 上通过；六幕在 `#123` 源码上通过，提交授权拒绝一幕在关掉拒绝时失败 |
| `make e2e-failure-recovery` | 单机真实栈：首次 Apply 失败后重建、Apply 中杀掉 host-supervisor、重置时旧代释放失败一次 | 在 `81d878f8` 上通过两次；`62295506` 上 3 passed |
| `make e2e-offensive-full` | 单机全流程，含一次自助重置 | 在 `81d878f8` 上通过一次；未在 `62295506` 上重跑 |
| `make e2e-multihost` | 两个 Firecracker worker 上的一整场比赛，证据须通过 `multihost_acceptance.assess` | 在 `c530cadc` 上通过一次（`e2e-worker-b0b6af435f70`）；`62295506` 上 3 passed |
| `make e2e-multihost-failures` | worker 上首次 Apply 失败后重建；释放失败后在 worker 上应急销毁 | 在 `c530cadc` 上通过一次；去掉“已释放即继续”的判断时第二幕失败；`62295506` 上 1 passed |
| Sysbox disposable fence acceptance（`*DisposableVM`） | 真实两 VM 可丢弃环境：签名 fencing 收据、host 观察、`reconcile-intents` 的 retain/absent、delete closure 与 reset 源 disposition | 2026-11-18 在本机新建的两 VM lab 上 5 项全部通过（`nested_kvm_qemu_started: true`）。lab 由 `scripts/acceptance/host_fencing.py create/prepare` 用固定 cloud image 创建；observer 二进制须是 `go test -c -o /tmp/sysbox-fence-observer.test ./pkg/hostexec`，测试读取 `SYSBOX_HOST_FENCE_ACCEPTANCE_ROOT` 与 `SYSBOX_GC_FENCE_LAB` |

这些结果的边界：

- 每套只通过一两次，不说明稳定性。
- 失败场景只用 Docker 赛题；Firecracker、libvirt 与隔离网络对象的清扫没有在真实对象上跑过。
- **从旧版本升级没有演练过。**
- 多宿主套件对宿主磁盘敏感：guest 磁盘文件所在的盘繁忙时，worker 的 Sysbox API 会停顿到执行授权（默认 30 秒）过期，Apply 被取消。2026-11-18 因此失败过两次。
- 重置后新一代落到另一个 worker 的情形没有出现过。
- 命令行宿主清点（`sysbox gc`、`gc plan`）与新增的残留清理路径只有单元测试与 `make ci`：真实 Docker/libvirt/Firecracker/隔离网络对象上的清理没有跑过。
- Destroy 处置未结 Adopt/Reset 有两幕真实 Docker 用例；Firecracker、libvirt 与隔离网络的对应场景仍只有单元测试。
- provider 子进程随 Run 取消已有阻塞假工具的回归用例；文件系统 I/O 本身不可取消，仍由执行授权期限封顶。
- `blocked` 的 apply 只有循环级与数据库测试：每一代都是新拓扑名，真实栈上没有触发它的路径。

## 3. 还剩什么

**sysfield**

- **诊断脚本**：`scripts/runtime_recovery.py` 只接受一个 Sysbox 地址，多 worker 下不可用。改为按 worker 清单工作，或由运行视图取代后删除。
- **未使用的计算**：`reconcile/loop.go` 算出孤儿拓扑但没有使用方。
- **升级演练**：用线上实例实际的旧镜像走一遍 `make release-rehearsal`。
- 数据库集成测试在同一个库上连续跑两次会失败（上一轮遗留的接入租约），早于本计划，需要单独修。

**Sysbox**

- **按策略保留或无法归属的残留**：libvirt 删域后保留的目录与磁盘（策略如此），以及连 `.managed` 记录都没有的目录（路径哈希不可逆，无法归属）；隔离网络若在“netns 已建、身份未写回”之间崩溃，观察与删除会明确拒绝并给出人工处理方式，但统一的人工处置命令/手册还没有。

升级与回退的限制（旧格式策略证据、升级前的未结创建动作、带 `destroy:` 处置的动作日志）已写入运维文档的升级一节。

## 4. 没有核实

- Firecracker 的 jail 准备阶段每一步的残留；manifest 停在 `starting` 且找不到进程时以 cgroup 为准是否足够。
- 线上那一例里 netns inode 被重用：代码机制吻合，旧命名空间的历史没有取得。
- Sysbox 是否还有 sysfield 以外的使用方。
