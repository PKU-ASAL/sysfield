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

升级步骤与前提见[运维](../operations.md#升级到独立-sysbox-与失败收尾迁移-037038)。

## 2. 验证到什么程度

当前验收镜像由 Sysbox `62295506` 构建。

| 套件 | 覆盖 | 结果 |
| --- | --- | --- |
| Sysbox `make test-incident-e2e` | API、Agent、host-supervisor 与真实 Docker 在一个进程内：Apply 中途失败、授权核对不应答、Apply 中重启 supervisor、Destroy 删不掉对象、Apply 在自检期间被取消 | 五幕在 `-race` 下三轮通过；每幕在对应修复回退时失败；`62295506` 上五幕再次通过 |
| `make e2e-failure-recovery` | 单机真实栈：首次 Apply 失败后重建、Apply 中杀掉 host-supervisor、重置时旧代释放失败一次 | 在 `81d878f8` 上通过两次；`62295506` 上 3 passed |
| `make e2e-offensive-full` | 单机全流程，含一次自助重置 | 在 `81d878f8` 上通过一次；未在 `62295506` 上重跑 |
| `make e2e-multihost` | 两个 Firecracker worker 上的一整场比赛，证据须通过 `multihost_acceptance.assess` | 在 `c530cadc` 上通过一次（`e2e-worker-b0b6af435f70`）；`62295506` 上 3 passed |
| `make e2e-multihost-failures` | worker 上首次 Apply 失败后重建；释放失败后在 worker 上应急销毁 | 在 `c530cadc` 上通过一次；去掉“已释放即继续”的判断时第二幕失败；`62295506` 上 1 passed |

这些结果的边界：

- 每套只通过一两次，不说明稳定性。
- 失败场景只用 Docker 赛题；Firecracker、libvirt 与隔离网络对象的清扫没有在真实对象上跑过。
- **从旧版本升级没有演练过。**
- 多宿主套件对宿主磁盘敏感：guest 磁盘文件所在的盘繁忙时，worker 的 Sysbox API 会停顿到执行授权（默认 30 秒）过期，Apply 被取消。2026-11-18 因此失败过两次。
- 重置后新一代落到另一个 worker 的情形没有出现过。
- 命令行宿主清点（`sysbox gc`、`gc plan`）只有单元测试与 `make ci`：真实 Docker/libvirt/Firecracker 对象上的清点没有跑过。
- `blocked` 的 apply 只有循环级与数据库测试：每一代都是新拓扑名，真实栈上没有触发它的路径。

## 3. 还剩什么

**sysfield**

- **诊断脚本**：`scripts/runtime_recovery.py` 只接受一个 Sysbox 地址，多 worker 下不可用。改为按 worker 清单工作，或由运行视图取代后删除。
- **未使用的计算**：`reconcile/loop.go` 算出孤儿拓扑但没有使用方。
- **升级演练**：用线上实例实际的旧镜像走一遍 `make release-rehearsal`。
- 数据库集成测试在同一个库上连续跑两次会失败（上一轮遗留的接入租约），早于本计划，需要单独修。

**Sysbox**

- **清点不到的残留**：Firecracker 已建目录但未写 manifest 的 VM；libvirt 从未定义成功的域留下的目录（删除域时也保留目录和磁盘）；隔离网络在写回 netns 身份之前被打断时删除失败。
- **NAT 网络的放行规则**：网络经清扫路径删除时，它在 `DOCKER-USER` 里的两条放行规则不会被删。
- **未结的 Reset 与 Adopt 动作仍使 Destroy 失败。**
- **说明能做什么**：拓扑查询给出阶段（含失败及原因）、未成功的资源、清点到的对象、当前允许的操作；宿主上的只读 `sysbox status <拓扑>`。
- 执行成功之后、提交时的授权核对如果失败，这次成功的 Apply 会被报告为失败；按代码阅读不会卡住，没有测试。

升级与回退的限制（旧格式策略证据、升级前的未结创建动作、带 `destroy:` 处置的动作日志）已写入运维文档的升级一节。

## 4. 需要决定

**跨宿主分片（Sysbox #93）是否从 Sysbox 中移除。** sysfield 已经不接受这类赛题；Sysbox 一侧保持不动，等确认。

## 5. 没有核实

- `remote/recover` 与 host-fence 的 `reconcile-intents` 在配置了可丢弃宿主的部署下能否解除卡死。
- Firecracker 的 jail 准备阶段每一步的残留；manifest 停在 `starting` 且找不到进程时以 cgroup 为准是否足够。
- 哪些 provider 调用不响应取消，会让执行器挂住。
- 线上那一例里 netns inode 被重用：代码机制吻合，旧命名空间的历史没有取得。
- Sysbox 是否还有 sysfield 以外的使用方。
