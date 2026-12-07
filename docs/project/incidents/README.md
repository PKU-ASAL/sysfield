# 生产事故记录

这里保存**真实发生过、且已定位**的生产事故。目的不是复盘故事，而是把一次故障变成可重复的回归：每条记录说明被破坏的不变量、第一层错误、恢复为什么没有自动发生，以及现在由哪个测试守住。

这不是任务看板，也不是历史归档。任务进度与未来工作缺口在[路线图](../roadmap.md)，行为变化在[变更记录](../changelog.md)。事故记录只保留仍然有指导价值的部分：故障机制、判定规则和回归入口。

## 索引

| 日期 | 事故 | 组件 | 状态 | 回归入口 |
| --- | --- | --- | --- | --- |
| 2026-11-27 | [执行授权滞留，旧场景环境的销毁无法开始](2026-11-27-stale-execution-grant-blocks-destroy.md) | Sysbox 执行授权与宿主停止回执；host-run relay；sysfield 清理诊断 | 机理已定位、触发步骤未证实；生产仍有 4 个拓扑未恢复；Sysbox 侧修复待评审 | 暂无；relay 诊断见 Sysbox 仓库 `TestHostRelayFailedStartKeepsItsOwnError`（PR 待合并） |
| 2026-11-26 | [从未建成的拓扑让 suspend 永久 state_conflict](2026-11-26-unadmitted-topology-blocks-suspend.md) | sysfield-match reconcile 的 suspend 结算；Sysbox 清理回执 | 管理员出口已修，按缺席结算待做 | `TestReleaseNeedsOperatorOnlyAfterRepeatedOperatorAnswers`；`TestAnAnsweringWorkerWithAStuckReleaseLetsTheResetMoveOn`（`make test-db`） |
| 2026-11-20 | [Office blog 的 Apache 启动竞态](2026-11-20-office-apache-startup.md) | 赛题 Docker 初始化 | 修复待合并 | `test_office_v2_contract.py`；`e2e-office-intranet-v2` |
| 2026-11-24 | [节点容器自行退出后整套拓扑销毁被拦](2026-11-24-node-exit-blocks-destroy.md) | Sysbox 刷新的附件观察；sysfield 展示 | 修复待合并 | Sysbox `attachment_absence_test.go`；特权端到端待补 |
| 2026-11-25 | [worker 节点 OOM 后拓扑销毁持续失败](2026-11-25-worker-node-oom-destroy-blocked.md) | worker 内存限制；Sysbox 拓扑销毁；sysfield 清理诊断 | 根因已定位，生产仍未恢复 | Sysbox `attachment_absence_test.go`；多节点 OOM/退出特权端到端待补 |
| 2026-11-21 | [未激活队伍无法选择或导出邀请](2026-11-21-team-activation-selection.md) | 比赛详情 HTTP 序列化 | 代码修复，待发布 | `TestCampaignTeamActivationStateVisibility` |
| 2026-11-16 | [选手重置长时间卡住](2026-11-16-reset-stuck.md) | Sysbox 策略证据与失败收尾；sysfield 恢复闭环 | 已修复 | `make e2e-failure-recovery`；Sysbox `make test-incident-e2e` |
| 2026-11-19 | [worker 容量准入被误判为 payload 冲突](2026-11-19-worker-admission-refused.md) | sysfield 适配与放置；部署容量 | 已修复 | `make e2e-worker-admission`；Go 适配器/reconcile 单测 |

## 故障模式矩阵

矩阵按“系统在压力或故障下应该怎么表现”组织，而不是按测试文件组织。新增事故时先判断它属于哪一行；如果都不属于，再加一行。

| 故障模式 | 触发条件 | 系统应有的行为 | 回归 |
| --- | --- | --- | --- |
| 容量或可达性暂时不足 | worker 拒绝接纳、没有可选 worker、心跳过期 | 不创建 Run；apply 保持 pending，退避重试；诊断 `waiting_for_worker` | `e2e-worker-admission`；placement 单测 |
| 不可变 payload 冲突 | 同一幂等 key 绑定了不同请求 | 不重试、不换 key；进入 `blocked`，等待重建/重置/归档接手 | 适配器与 reconcile 单测 |
| 镜像主进程与初始化竞态 | provisioner 的重载隐式另起服务 | 等待镜像主进程，只发重载信号；超时必须失败 | Office contract 单测；`e2e-office-intranet-v2` |
| 首次 Apply 在 worker 上失败 | 构建中途失败、资源障碍 | 关闭 Run 并产生停止回执；按预算重建；旧代在原 worker 释放 | `e2e-failure-recovery`、`e2e-multihost-failures` |
| 从未建成的拓扑被当作旧环境清理 | apply 多次收敛超时，Sysbox 无持久状态、无资源，操作仍带 run 引用 | 管理员可在健康 worker 上确认残留以解封队伍（释放连续 `needs_operator`）；证明该拓扑从未存在后按缺席结算，不下发 Destroy；不得伪造清理回执 | `TestReleaseNeedsOperatorOnlyAfterRepeatedOperatorAnswers`、`TestAnAnsweringWorkerWith*`；按缺席结算待补 |
| 执行授权滞留，销毁无法开始 | 某次 Apply 未收敛而授权仍为 active，之后每次 Destroy 换新 action_id 均与旧授权冲突 | 销毁不应被已证明从未开始的旧授权永久阻断；授权只能凭宿主签名的停止回执退役；不得由控制面伪造 | 暂无（修复待 Sysbox 评审） |
| 执行进程被中断 | Apply/Destroy 进行中 host-supervisor 或 agent 被杀 | 恢复时先证明子进程终止，再提交终态；授权不得凭过期释放 | `e2e-failure-recovery`；Sysbox `test-incident-e2e` |
| 证据身份冲突 | 命名空间 inode 复用、旧策略记录残留 | 按命名空间生命周期区分；旧证据无法证明时拒绝，不回退 inode | Sysbox policy lifetime 单测 |
| 释放反复失败 | 外来端点占用网络、清理回执不完整 | 每轮先问 worker 是否已释放，再按退避重试；升级为 `needs_recovery`；人工在原 worker 上销毁后自行推进 | `e2e-multihost-failures`、`e2e-failure-recovery` |
| 切题时新旧环境并存 | 旧租约已撤销，数据面 Destroy 异步完成 | 容量按未释放计入；放不下时等待/重试，不得把等待变成重建 | `e2e-multihost`、`e2e-worker-admission` |
| 放置记录缺失或 worker 下线 | 多 worker、清单变化、升级遗留 | 不猜测归属；已放置的拓扑只发往原 worker；明确报错 | placement/适配器单测；`e2e-multihost` |
| 归档时仍有未释放资源 | 未完成清理、失败释放 | 归档等待清理完成；残留必须是错误而不是成功 | 各真实套件的 cleanup 断言 |
| 节点自行退出后其附件消失 | 外部停止或 OOM killer 终止节点容器，veth 随命名空间删除，保存的链接索引查不到 | 刷新能证明索引、名字、所有权三者都不存在时视为已不存在，销毁继续并给出释放证明；链接被别的接口占用或归属不明时保持阻断 | Sysbox `attachment_absence_test.go`；特权端到端待补 |
| 观测证据不完整 | 导出中断、Loki 不可用、manifest 前缀变化 | 缺失/截断是错误；续传绑定已提交前缀与偏移 | `e2e-observation-export`、export 单测 |
| 权限与租约越界 | 跨队请求、撤销后重连、旧包复用 | 撤销立即失效；跨队不可读写；旧租约不复活 | `e2e-access`、`e2e-boundaries` |
| 切题、回切与重置的代际组合 | 多 worker 上三题顺序切换、回切、玩家重置 | 回切同代重复提交不重复计分；重置后旧 flag 拒绝、新 flag 按 objective 只计一次；新代遥测按 generation 导出与在线读取 | `e2e-multihost-lifecycle` |
| 计分与重置的并发冲突 | 重复提交、并发重置、配额耗尽 | 只计一次；旧 flag 判错；冲突有明确 409 且不部分生效 | `e2e-office-intranet*reset`、reset 单测 |

## 新增一条记录

1. 复制 [模板](TEMPLATE.md)，文件名用 `YYYY-MM-DD-简短英文 slug.md`。
2. 先写“期望行为”，再写时间线；把事实、推断和决定分开。
3. 根因按层归因：直接故障、放大故障、恢复缺口；明确哪一层是 Sysbox、哪一层是 sysfield。
4. 找到或补一个可重复的回归；记录命令、文件和断言，不只写“已验证”。
5. 更新本页索引与故障模式矩阵；如果是行为变化，同时更新 [CHANGELOG](../changelog.md)。
6. 不写个人姓名、密钥、令牌、flag 原文；运行 ID 和拓扑名可以保留。

测试套件如何选择、各命令的前置条件见 [测试与验收](../../../tests/README.md)；完整套件地图见 [tests/e2e/README.md](../../../tests/e2e/README.md)。
