# 运行架构实施计划

[运行架构](runtime-architecture.md)描述目标形态。本文记录现状与目标的差距，以及按什么顺序、用什么验收把它补齐。每个工作项一个 PR。

## 1. 现状

### 1.1 已经符合目标的部分

| 部分 | 状态 |
| --- | --- |
| 每个 worker 的接入网关、子网库存 | 已合入 `dev` |
| 观测归档留在 worker，gateway 联合读取与写入口 | 已合入 `dev` |
| worker 清单、放置记录、按拓扑路由（`core/placement`、`app/placement`、`adapter/sysbox/fleet.go`、迁移 `037`） | 已合入 `dev`（#49） |
| worker 栈自带一套 Sysbox；控制面不运行 Sysbox；移除跨机密钥交换 | 已合入 `dev`（#49） |
| 导入时拒绝跨宿主分片赛题；清理只认所属宿主的回执 | 已合入 `dev`（#49），只有单元测试 |
| 管理员运行视图接口 `GET /v1/assignments/{id}/runtime` | 已合入 `dev`（#49）；页面未做 |

### 1.2 实测

- **两个 worker 各跑一套独立 Sysbox**（运行 `e2e-worker-f6e8dad05b1f`）：用单机初始化步骤即可，无需交换密钥；两边同名拓扑、同一 Run ID、同一地址互不影响。
- **`make e2e-multihost` 在新形态下跑了两次**：一次通过（`e2e-worker-3c7cfcc0600c`，四个环境，每个 worker 两个，含观测读取与导出）；一次失败（从干净检出，含全部提交），原因是下面的 S2 与 S3。
- **Sysbox 的修复合入后重跑了三次，全部通过**（2026-11-17，sysfield `439187f6`，镜像由 Sysbox `383c8357` 构建；运行 `e2e-worker-3b6b1fb26f06`、`e2e-worker-1c6462314529`、`e2e-worker-cc78642c6ee6`，各约 5 至 6 分钟）。此前失败的那次是授权核对超时取消了网络创建，#101 之后没有再出现；三次通过与此相符，但次数不足以证明它不会再发生。这个套件只走正常路径，没有任何 Apply 失败、重置或应急清理，所以它不验证 #99、#102、#103 的收尾与清理。
- **合并全部修复后的版本**（2026-11-18，sysfield `071ae3f4`，Sysbox `81d878f8`）：`e2e-multihost` 先失败两次，宿主空闲后通过一次（`e2e-worker-8be6116a5ea3`，6 分钟）。失败的两次里 worker 的 Sysbox API 停顿数十秒，执行授权到期，Apply 在自检探测期间被取消。两次失败之后、无测试运行时测到宿主 I/O 压力约 36%、放置 guest 磁盘文件的机械盘利用率约 100%，写入者是同一块盘上的其他负载；通过的那次开始前压力约 4%，套件自身把它推到约 50%。失败期间没有直接采样。第一次失败里四个环境以 `assertion_failed` 最终失败且不重建：Sysbox 把被取消的探测记成了断言失败，已由 Sysbox #107 修复并合入（Sysbox `dev` `c530cadc`）。`e2e-offensive-full` 在 `81d878f8` 上通过。
- **同一个卡死状态出现过三次**：线上比赛（Apply 在第 31 个动作上报策略身份冲突）、验收运行（授权核对超时）、人为杀掉 host-supervisor。终态相同：Apply 的执行授权不关闭，之后的 Destroy 在申请执行授权时得到 `409 Conflict`。现有的恢复入口（`remote/observe`、`remote/recover`、host-fence、再次重启）都不能解除。

### 1.3 差距

**Sysbox**（位置以 `dev` @ `ddbed0be` 为准；`dev` 现为 `4b2dbbdd`）

| # | 差距 | 位置 |
| --- | --- | --- |
| G1 | 策略证据文件的键是 netns 设备号、inode 和策略名，inode 重用后新命名空间会读到旧记录。**已由 Sysbox #96 修复**：键改为宿主 boot UUID、netns cookie 和策略名。遗留：旧格式的证据文件仍会报“需要验证迁移”，没有自动迁移 | `pkg/provider/network/policy_evidence.go`、`policy_namespace_identity.go` |
| G2 | 授权核对返回任何错误都取消执行，不区分拒绝与超时；间隔 1 秒、超时 2 秒是常量 | `pkg/hostsupervisor/run_async.go:92-97,274-303` |
| G3 | Apply 在写过动作日志之后失败时什么都不提交：宿主账本停在 `intent`，执行授权不关闭，Run 等到租约到期（默认 30 分钟）才失败 | `pkg/hostexec/host_executor.go:139-163`；恢复的三处动作类型限制在 `pkg/effectgate/run_execution.go:268`、`pkg/hostsupervisor/interrupted_recovery.go:32`、`pkg/hostexec/host_interrupted_recovery.go:16` |
| G4 | Destroy 在运行时层面也会被拒：前一次执行留下的未结算动作不在销毁计划里时报 `lies outside approved scope`；别的 Run 有未结算动作时不能写新的意图 | `pkg/runtime/action_recovery.go:90-161`、`pkg/persistence/repository.go:447-449` |
| G5 | 动作只有 `succeeded` 与 `uncertain`：provider 的任何错误都记为 `uncertain`，包括发出调用之前的拒绝 | `pkg/runtime/convergence.go:451,522-533` |
| G6 | 清理回执只断言 Sysbox 自己的记录为空，不清点 provider | `pkg/hostexec/executor.go:226-231`、`cleanup_proof.go:12-36` |
| G7 | 按身份的清点只存在于命令行内部：覆盖 Docker 容器与网络、libvirt 域、Firecracker VM；不覆盖隔离网络；要求拓扑记录仍在 | `cmd/sysbox/commands/gc_cmd.go:178-263` |
| G8 | 拓扑查询不说明能做什么、为什么被拒；没有宿主上的只读查看命令 | `pkg/controlplane/conditions.go:193-216`、`pkg/api/cleanup_inspection.go:78-197` |
| G9 | 取消不等执行器退出，也不记录任何东西 | `pkg/hostsupervisor/run_async.go:538-554` |

**sysfield**

| # | 差距 | 位置 |
| --- | --- | --- |
| H1 | 释放的执行失败后，日志行进入 `failed`，没有任何出口；重置、归档、恢复、放置负载都被它挡住 | `internal/app/reconcile/runtime_operations.go:156-157`、`internal/adapter/postgres/runtime_operations.go` |
| H2 | Apply 被拒为内容冲突的行（`blocked`）没有出口，还会一直挡在判定之前，环境连超时失败都得不到 | `internal/app/reconcile/apply_operations.go:70-72`、`internal/adapter/postgres/apply_operations.go:66` |
| H3 | 运行视图只有接口，没有页面 | `apps/match/src/features/environments` |
| H4 | 选手页面只读阶段，不读失败原因；最终失败时仍提示“状态会自动更新” | `apps/match/src/features/contestant/pages.tsx:52-57,454-457` |
| H5 | Sysbox 的用词出现在 core 与 app：`AgentID`、`agent.v1`、`SysboxRevision`、Sysbox 的错误码表、`resupply` | `internal/app/access/ports.go:104-131`、`internal/core/campaign/assignment.go:99-102`、`internal/app/reconcile/runtime_ports.go:50,99-106` |
| H6 | 诊断脚本只接受一个 Sysbox 地址，给失败的清理行的建议控制器无法执行 | `scripts/runtime_recovery.py:214-232,279` |
| H7 | 前端查找后端从不发出的事件原因；孤儿拓扑被算出来但没有使用；若干不可达的分支 | `apps/match/src/features/environments/pages.tsx:453`、`internal/app/reconcile/loop.go:143,175-186` |
| H8 | 双 worker 全流程验收没有覆盖 flag、A/B 榜、重置、接入撤销，也没有失败场景 | `tests/e2e/test_multihost.py` |

## 2. 工作项

### Sysbox

前三项互相独立。S1 让线上那一例的首发故障不再出现，S2 让验收套件里的首发故障不再出现；一旦仍有 Apply 中途失败，S3 让它立即结束，S4 让它能被清理。S3 单独不足以让失败的拓扑恢复可用。

**S1 策略证据不随 inode 重用而误关联**（G1）：已完成，不是本计划实施的

- Sysbox #96 已合入 `dev`：证据以命名空间的生命期（宿主 boot UUID 加内核的 netns cookie）和策略名为键，文件名带 `v2-` 前缀。它明确不用拓扑 UID 作键，也不回退到 inode。
- 限制（来自该 PR 的文档）：需要与 `sysbox` 同版本的 `sysbox-netns` 和支持 netns cookie 的内核，否则拒绝操作；遇到旧格式的证据（包括 `deleted`）报告需要验证迁移并保留原文件，不提供自动迁移或强制清除；因此存在旧策略证据的活动实例不能直接滚动升级。
- 对本计划的影响：验收用的 Sysbox 镜像需要从新的 `dev` 重新构建，并带上匹配的 `sysbox-netns`。线上实例升级前要按上述限制安排。

**S2 授权核对没有答复时不取消执行**（G2）：已合入 Sysbox `dev`（#101）

- 执行中的核对只在得到拒绝或无法识别的错误时取消；超时、连接失败、API 返回 5xx 时不取消，最长持续到该授权到期。接纳与提交时的核对不变。
- 这改变了一条被测试固定的行为：原测试要求“授权方无响应即关闭授权”，现在改为“在授权到期时关闭”。需要 Sysbox 的评审者确认。
- 已验证：新测试先失败（无响应 25 毫秒即被取消）后通过；`hostsupervisor`、`effectgate`、`hostexec`、`agentexec`、`api` 包的测试；相关测试带 `-race` 跑三遍。真实宿主上的“API 暂停应答数秒”还没有跑。
- 没有覆盖：执行成功之后提交时的核对如果失败，这次执行不会按成功提交。按代码阅读，这时检查点已写入，恢复会在一秒内把它关闭为失败，不会卡住，但一次成功的 Apply 被报告为失败；没有测试验证。单独跟进，不归入 S3。

**S3 执行结束即关闭**（G3、G9）——已合入 Sysbox `dev`（#99）

- 失败的 Apply 在执行器返回、子任务确认停止后立即提交失败结果并签发停止回执，不等租约到期。取消（包括 watchdog 取消）使执行器带错误返回，走同一条路。
- 在记录任何删除动作之前失败的 Destroy 同样立即结束，结果不可恢复，不含清理回执。原计划没有这一条：只关闭 Apply 的话，随后的 Destroy 会被运行时拒绝并成为下一个开着的授权。
- supervisor 重启后，中断的 Apply 和未记录删除动作的 Destroy 在恢复拿到执行器锁、确认子任务已停之后按同样规则收尾。
- 回执格式不变。原计划给 `quiescence` 增加一个取值，核对代码后取消：API 本来就接受任意终态的宿主回执，回执说的是执行已停，动作的效果由动作日志表达。
- 没有做，移到 S5：拓扑阶段 `failed` 与原因、资源的 `tainted` 标记。它们是拓扑查询的字段。
- 改变了被测试固定的行为：中断的 Apply 原来要求不被恢复；停止回执原来不允许用于“任意错误、丢失的应答、冷启动的意图”。需要 Sysbox 的评审者确认。
- 已验证：测试先失败后通过（执行器层用真实 coordinator 和执行器，Apply 在一次 provider 创建之后失败）；`pkg/api` 在三种存储上确认 Apply 的授权开着时 Destroy 被拒、提交失败回执后签发成功；`go vet`、`go test ./...`、相关包带 `-race` 并接 PostgreSQL。
- **S3 之后 Destroy 仍不能成功。** 授权不再挡它，运行时以“pending action … lies outside approved scope”拒绝，随后这个 Destroy 被立即关闭。现象从“每次操作等 30 分钟得到 409”变成“每次 Destroy 立即失败并给出原因”。能清理要等 S4。
- 没有在真实宿主上跑。

**S4 Destroy 自己看清现状再删**（G4、G6、G7）——已确认可以对 Destroy 不要求 provider 的静止证明，实施中

读代码后确认的事实，决定了拆分方式：

- Destroy 不加载拓扑配置，运行时里的图是空的（`runtime/operation.go` 的 `PrepareOperation`）。失败的创建如果没有留下对象标识（provider 在登记对象之前就报错或被打断，三次事故都属于这种），Destroy 无法按配置去找它，只能靠按拓扑身份的清点。所以清点不是可选的增强，是 Destroy 能成功的前提。
- 清点和按身份删除的零件已经存在，但散落在别处：各 provider 都有按身份核对后删除的函数（`DeleteManagedExternal`、Docker 网络的 `DeleteManagedNetworkExternal`），Firecracker 有 `ListManagedNodes`；Docker 和 libvirt 的清点写在命令行 `gc` 里。隔离网络在创建任何对象之前先写所有权记录（`/var/lib/sysbox/networks/<摘要>.json`，含身份与完整规格），可以据此清点和删除，`gc` 没有用到。
- 动作日志的“处置”在围栏流程之外只是一个标记字段，没有其他读取方依赖它的来源，Destroy 可以写入自己的处置。

分三个 PR：

- **S4a provider 清点能力**——已合入 Sysbox `dev`（#102）。`driver.OwnedInventory`：列出并删除某个 owner 名下的全部对象，Docker（容器、NAT 网络）、libvirt、Firecracker、隔离网络各自实现。不改变任何现有行为。命令行 `gc` 的预览没有改用它，两处清点暂时并存。
- **S4b Destroy 用它**——已合入 Sysbox `dev`（#103）。Destroy 依次：用 handler 删除未结创建已知的对象；清点并删除不在状态里的对象；把其他 Run 的未结创建、读取、删除标记为由本次 Destroy 处置；照常删除状态里的资源并再清点一次；之后才出具清理回执。只清点本拓扑用过的 provider（镜像里装着 `virsh` 而只跑 Docker 的宿主没有 libvirtd，全部都问会让每次 Destroy 失败），为此创建意图里新增 `provider` 字段。
- **S4c 失败之后的 Apply**——已合入 Sysbox `dev`（#104）。评估后没有让 Sysbox 强制“失败的拓扑只接受 Destroy”，只把拒绝的错误信息改为指明先 Destroy。理由：真实失败（provider 报错、被取消、执行器消失）之后 Apply 本来就被拒绝，强制规则不增加安全性；唯一能继续的情形是 provider 调用已成功返回、只差写状态，这时靠观察补记录是安全的，强制规则会把它一并禁掉；失败后重建还是继续是调用方的策略，sysfield 已经一律重建。就地替换失败的资源（Terraform 的做法）没有做，目前没有使用方。节点级操作在失败拓扑上的行为没有核实。

S4a、S4b 的已知缺口，都写在各自的 PR 里：

- 完整的 API、Agent、host-supervisor 链路上的事故重现见 F3（Sysbox #105、#106）。真实 provider 只验证了 Docker 的 NAT 网络和容器（本机 daemon）。
- Firecracker 已建目录但未写 manifest 的 VM、libvirt 从未定义成功的域留下的目录不会被清点到；libvirt 删除域时保留目录和磁盘；隔离网络在写回 netns 身份之前被打断时删除会失败。
- 未结的 Reset 和 Adopt 动作仍然让 Destroy 失败。
- **升级前已经卡住的拓扑**：其未结的 node 或 router 创建动作没有 `provider` 字段，Destroy 会要求本机全部 node provider 都能清点，只跑 Docker 的宿主上会因 libvirt 不可用而失败。未结的是网络或防火墙动作时不受影响。
- 带 `destroy:` 处置的动作日志不能被旧版本程序读取，回退时受影响的是做过这种 Destroy 的拓扑。

验收：S3 的三种失败之后 Destroy 都成功且可重复；状态里没有记录但带本拓扑身份的对象被删除；Firecracker 与 libvirt 各一条，VM 启动途中杀掉 host-supervisor，Destroy 之后没有残留的进程、域、目录和 cgroup。

**S5 说明能做什么**（G8、G5）

- 拓扑查询增加阶段（含 `failed` 及原因 `error` 或 `lost`）、`tainted` 的资源、清点到的对象、当前允许的操作与原因码。阶段与 `tainted` 原列在 S3，属于查询字段，归到这里。
- 宿主上的只读 `sysbox status <拓扑>`。
- G5 不改：`tainted` 已经表达了“没有成功”，不需要给动作增加“失败”状态。

### sysfield

**F0 合入已完成的分支**：已合入 `dev`

- `feat/worker-independent-sysbox`：清单与放置、worker 栈、拒绝分片、运行视图接口。放置表的迁移在合入时改为 `037`（`036` 已被 `dev` 上的另一项迁移占用）。
- 合入后用新的 Sysbox 镜像重跑 `make e2e-multihost` 三次，全部通过（见 1.2）。失败场景的验收仍归 F3。

**F1 运行日志没有死路**（H1、H2）——已合入 `dev`（#52）

- 释放行处于 `failed` 时，执行器每轮先查 cleanup-inspection：拓扑已带当前回执释放（例如有人在 worker 上应急 Destroy），就从该行直接进入元数据删除；否则退避之后把它交给同一意图的下一次尝试。新的一行有自己的 operation key（原 key 之后加 `:retry-N`），因为 worker 会对见过的 key 返回它已有的那次失败的 Run。迁移 `038` 增加 `retry` 列并把意图的唯一约束扩展到尝试次数。
- 退避 30 秒起、加倍、最长 10 分钟，不设上限；失败 5 次后运行视图的诊断从 `retrying_cleanup` 升为 `needs_recovery`。
- `blocked` 的 Apply 与 `apply_failed` 同样处理：判定为失败，由重建、暂停或归档交给清理。
- 验收：执行器单元测试；循环级测试重现事故在控制面一侧的全过程（Apply 失败 → 换代 → 旧代 Destroy 失败两次 → 第三次成功 → 新一代就绪）；PostgreSQL 集成测试覆盖交接的原子性与互斥、新旧行的归属、blocked 的交接。去掉修复时这些测试失败。
- 真实 worker 上的验证见 F3 的 `e2e-failure-recovery`。重试期间每轮多一次对 worker 的 cleanup-inspection 查询。

**F2 给人看的状态**（H3、H4、H7）

- 管理端环境详情显示每一代的拓扑名、worker、最新运行日志与诊断；“需要处理”醒目标出。——已实现（环境详情页“运行位置”），浏览器测试覆盖。
- 选手页面显示失败原因，以及是会自动重试还是需要申请重置；去掉最终失败时的“会自动更新”。——已实现，浏览器测试覆盖；选手只看到按失败类别给出的说明，不显示内部失败信息。
- 清理前端里对不存在的事件原因的查找。

**F3 验收补全**（H8）——失败场景进行中

- 事故重现，两层各一套，每个用例都在修复回退时确认过失败：
  - Sysbox `make test-incident-e2e`（#105）：API、Agent、host-supervisor 与真实 Docker 在一个进程内；Apply 在若干动作成功后失败、授权核对 5 秒不应答、Apply 中途重启 supervisor，三者之后 Destroy 出具空清理回执且可再次 Apply。
  - sysfield `make e2e-failure-recovery`（`tests/e2e/test_failure_recovery.py`）：真实栈上，首次 Apply 失败后自动重建并释放旧代；Apply 中 host-supervisor 进程被杀后仍得到就绪环境；重置时旧代释放在 worker 上失败一次，F1 重试后重置完成。
  - 第三幕在 Sysbox `383c8357` 上发现了 #99 的 Destroy 对应物：删除动作失败的 Destroy 不关闭 Run（`Destroy effect outcome remains uncertain` 反复出现），释放行永远拿不到结果。已由 Sysbox #106 修复并加入其事故套件；sysfield 套件须用含 #106 的镜像。
  - 两套都已合入（Sysbox `dev` `81d878f8`，sysfield #55）。用 Sysbox `81d878f8` 构建的镜像重跑 sysfield 套件，三幕通过（2026-11-18，3 分 18 秒），宿主无残留。只跑过单机 Docker；每套各通过两次，次数不足以说明稳定性。
- `blocked` 的 Apply 只有循环级与数据库测试：现有流程里每一代都是新拓扑名，真实栈上没有触发它的路径。
- `e2e-multihost` 已加入 flag 提交、A 榜、B 扣分、重置与旧接入失效、归档与清理库存；第三个用例要求整次运行的证据通过 `multihost_acceptance.py` 的 `assess`。通过两次：`e2e-worker-c9e16da57f75`（Sysbox `81d878f8`，提交前的工作树）与 `e2e-worker-b0b6af435f70`（Sysbox `c530cadc`，提交 `081df066`，工作树干净，9 分 17 秒）。两次里被重置的队伍的新一代都落在原 worker 上，换 worker 的情形没有出现过。
- 多宿主上的失败场景是 `make e2e-multihost-failures`：环境的首次 Apply 在 worker 上失败后重建，失败的一代在记录的 worker 上释放且不误删不属于它的容器；释放在 worker 上反复失败，在该 worker 上应急 Destroy 后控制面不等下一次重试就自行推进。在 Sysbox `c530cadc` 上通过一次；去掉控制面“已释放即继续”的判断后第二幕失败（重试次数多一次）。

**F4 收拢 Sysbox 用词**（H5、H6）

- core 与 app 改用 worker、执行引用等自己的词；Sysbox 的错误码表移入适配层并映射为少量通用原因。
- 诊断脚本改为按 worker 清单工作，或由运行视图取代后删除。
- 纯重构，不改行为；排在最后。

## 3. 顺序

```
S1 ─┐
S2 ─┼─▶ F0（套件稳定后合入）─▶ F1 ─▶ F3
S3 ─┘                              ▲
S4（已确认）────────────────────────┘
S5、F2、F4：不阻塞其他项，随时可做
```

1. S4：S4a、S4b 已由 #102、#103 合入；S4c 缩小为改错误信息，由 #104 合入。S1 由 Sysbox #96 完成；S2 由 #101 合入（#98 的头指针指错了提交，合并只带入了设计草稿，已由 #100 回退）；S3 由 #99 合入；同一问题的较窄方案 #97 已关闭。
2. F1：已由 #52 合入。
3. F3：失败场景两层套件已合入（Sysbox #105、#106，sysfield #55）；多宿主正常路径与失败场景的套件已写完。
4. S5、F2、F4：穿插进行。

## 4. 验证方式

- 每项先写失败的测试再实现；并发代码跑 `go test -race`。
- sysfield：`go vet`、`go test ./...`、一次性数据库上的集成测试、`python3 -m pytest tests/python tests/e2e/unit`；涉及前端的项跑 lint、类型检查与浏览器测试。
- Sysbox：按其仓库的检查与验收脚本；S3、S4 用真实宿主上的用例。
- 双 worker：`make e2e-multihost`，串行执行，证据写入运行目录。

数据库集成测试目前在同一个数据库上连续跑两次会失败（上一轮遗留的接入租约），这在 `dev` 上已经存在，与本计划无关，但会影响重复执行，需要单独修。

## 5. 需要决定的事

1. ~~S4 是否可以对 Destroy 不要求 provider 的静止证明。~~ 已确认可以（2026-11-17）。
2. ~~Sysbox 设计草稿放在哪里。~~ 草稿已经过时（仍写着 `failed` 只接受 Destroy、libvirt 删除目录、尚未实现的阶段与 `sysbox status`），分支已删除。已实现的行为写在 Sysbox 的 `docs/interfaces.md`，目标架构以本目录的 [runtime-architecture.md](runtime-architecture.md) 为准。
3. ~~F0 是否等套件稳定。~~ 已合入，套件重跑归入 F3。
4. **跨宿主分片（Sysbox #93）是否从 Sysbox 中移除。** sysfield 已经不接受这类赛题；Sysbox 一侧保持不动，等确认。

## 6. 没有核实的部分

- `remote/recover` 与 host-fence 的 `reconcile-intents` 在配置了可丢弃宿主的部署下能否解除卡死：没有这样的环境，没有试。
- Firecracker 的 jail 准备阶段每一步的残留；manifest 停在 `starting` 且找不到进程时以 cgroup 为准是否足够。
- 哪些 provider 调用不响应取消，会让执行器挂住。
- 线上那一例里 netns inode 被重用：代码机制吻合，旧命名空间的历史没有取得。
- Sysbox 是否还有 sysfield 以外的使用方。
