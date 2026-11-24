# 2026-11-24 节点容器自行退出后，整套拓扑的销毁被反复拦住

- 状态：修复待合并（Sysbox PR #130，特权端到端用例尚未跑过）
- 影响：生产一台 worker 上一个赛题拓扑的第 0 代无法释放；其余 18 个容器在退出节点之后仍运行，资源被长期占用；持续至少 13 小时仍未恢复
- 首次发现：生产复盘报告，2026-11-24；现场只读核实于同日
- 组件：Sysbox（直接故障）；sysfield-match（等待释放证明，无补救手段，也没有把原因展示出来）
- 回归入口：Sysbox `pkg/provider/network/attachment_absence_test.go`（单元）；特权端到端用例待补，见“回归”

## 期望行为

一个节点的容器先于清理退出（外部原因，如选手侧停掉了服务）之后，它的网络附件随之消失。管理员或控制器销毁该拓扑时，Sysbox 应当能证明“这个附件已经不存在”，继续清理其余资源，并给出释放证明。只有无法证明归属（索引被别的链接占用、命名空间身份对不上）时才应当保持阻断。

## 时间线

时间为北京时间。以下均是现场只读核实到的事实。

- 10:03:02：该拓扑的 `backupdb` 节点容器退出，退出码 0，未被 OOM 杀死，重启策略为 `no`。
- 10:33:19：第一次销毁（控制面侧是 `suspend` 操作）开始，约一秒后失败。
- 10:33 至 22:57：Sysbox 记录 72 次相同的 `destroy` 失败；控制面对应 72 条 `suspend` 操作以 `observation_unknown` 结束，累计重试 186 次，间隔约 10 分钟。
- 22:27 起：另有一个 `destroy` 以 `lease_expired` 失败，控制面同一时段对 `suspend` 连续重试 243 次后以 `lease_expired` 结束。原因未查（见“残余风险”）。
- 23:19：控制面仍有一个运行中的 `suspend`；其余 18 个容器 `Up 26 hours`。

## 症状

- 管理员看到该 Assignment 的第 0 代一直没有释放，控制面一直等待 worker 的释放证明。
- 控制面 api 与 gateway 日志、worker 的全部 10 个服务容器日志里**都看不到**错误文本；真正的错误只存在于 Sysbox 数据库 `sysbox_runs` 的 `error` 字段。排查者只看日志会得出“没有错误”。
- 同一台 worker 上还有另一套名字相同的 `backupdb` 节点（另一个拓扑，仍在运行），排查时容易混淆；拓扑 ID 才是唯一标识。

## 根因

**直接故障（Sysbox）。** 销毁前先做刷新。刷新按保存的接口索引在 bridge 命名空间里查链接。节点容器退出后，Docker 拆掉它的网络命名空间，veth 对端随之被删，宿主侧的链接也不存在了。`ObserveAttachment`（`pkg/provider/network/bridge_tap.go`）此时返回一个**没有错误类别**的 `fmt.Errorf`：`attachment link replaced or absent: Link not found`。刷新只把 `ErrorNotFound` 类别当作“已不存在”，其余一律记为未知，而 apply 与 destroy 都拒绝处理未知。

同一件事在两条路径上判断不一致：删除路径（`DeleteOwnedAttachment`）与 `useOwnedAttachment` 把链接缺失当作已不存在，只有观察路径没有分类，所以销毁在计划阶段就被拦下，根本走不到删除。

**放大故障（Sysbox，由代码推断，未单独验证）。** 一个节点的“未知”拖住整个拓扑的计划，所以另外 18 个容器也销毁不了。同一个刷新也用于 reset 和重新 apply，所以这几条路径预期会被同样拦住。

**恢复缺口（sysfield）。** sysfield 的设计是正确的：没有释放证明就不认为已释放，所以一直等、一直按退避重试。但是：

- 没有任何补救手段；放弃等待只是让队伍用新一代继续，旧代继续隔离，清理仍然要靠 Sysbox。
- 错误原因没有展示出来：运行页只看到 `observation_unknown`，72 次重试无声地过去。
- 同一个确定性错误连续失败，现在只升级关注（5 次后），不会变成“需要人工处理”。

**未确认的部分。** 容器为什么退出，没有证据：只能确定它以 0 退出，没有 OOM，且退出发生在第一次销毁之前约 30 分钟。是否由选手侧停止服务无法从现有证据确定。

## 证据

- 容器：退出时间 `2026-11-24T02:03:02Z`（即 10:03:02），`exit=0 oom=false restart=no`；同一拓扑代 19 个容器中 18 个运行。
- Sysbox `sysbox_runs`：该拓扑 73 次 `failed`；其中 72 次 `op=destroy`、`error_code=observation_unknown`，错误文本为 `observation unknown: sysbox_node.backupdb: attachment link replaced or absent: Link not found`；1 次为 `lease_expired`（可恢复）。
- 控制面 `assignment_runtime_operations`：该 Assignment 72 条 `suspend` 为 `handed_off`、`error_class=unknown`、`last_error=observation_unknown`。
- Sysbox 保存的链接记录（生命周期聚合里 `backupdb` 的附件）：类型 `veth`，host 端名字 `vh-29e38441`，接口索引 `587627625`，带所有权 alias。
- 链接现状：该索引、该名字、该 alias 在主机默认命名空间和该拓扑全部 11 个网络命名空间里**都查不到**；整台机器上没有任何带 `29e38441` 的链接。即“已消失”，**不是**“索引被别的链接复用”。
- 生产 worker 运行的 Sysbox 为 `sysbox:ca51dd56`；该处刷新的错误检查与当前 dev 完全相同，所以升级到当前版本也修不了。

## 修复

Sysbox PR #130：新增只给刷新用的 `ObserveAttachmentForRefresh`，做与原来相同的全部检查，**只有**保存的索引、名字、所有权 alias 三者都查不到，且 bridge 的身份证明仍成立时，才返回 `ErrorNotFound`，节点被标为已漂移，销毁继续。以下情形保持阻断：查询本身失败（权限、超时）、索引处是另一个链接、链接改名但仍带 alias、命名空间身份不一致。`ObserveAttachment` 本身不变，因为创建路径也用它，那里“刚建的链接查不到”必须是错误。只有 Docker 与 Firecracker 的 `Observe` 两处改用新入口。

sysfield 不需要改动，也没有迁移：它本来就在等 Sysbox 的释放证明。

## 回归

- 已有：`pkg/provider/network/attachment_absence_test.go`，六种情形（三者都缺失得 NotFound；名字存在、alias 被占、索引处是别的链接、查询错误、命名空间不一致都保持阻断），并做过变异检查。证明的是“判定正确”，不证明清理一次成功。
- **未有**：特权端到端用例（多节点拓扑，一个节点退出后销毁，要求销毁成功、worker 权威库存为空、控制面完成暂停三项同时满足；以及重置不被拦）。没有它，就不能说“修复后可以清理”。

## 残余风险

- 修复之后可能出现**下一个**阻断：现场只看到了第一个。
- `lease_expired` 那一段（22:27 起）原因未查。
- 同一模式还在 `ObserveVMCircuit` 与 Firecracker 的 `attachment_start.go`，没有改。
- 生产仍运行旧镜像；补丁要走 Sysbox 自己的发布与升级演练，而升级演练至今没做过。
- 补丁上线前**不要**在 worker 上手动删除容器：Sysbox 状态仍显示存在，sysfield 依旧不认账，还会留下更难判断的残留。
- sysfield 侧的体验问题仍在：同一确定性错误不会升级为“需要人工处理”，管理端也不显示“哪个拓扑被哪个未知资源拖住”。

## 相关

- Sysbox PR #130
- [卡住的环境](../../runbooks/stuck-environments.md)
- [2026-11-16 选手重置长时间卡住](2026-11-16-reset-stuck.md)
