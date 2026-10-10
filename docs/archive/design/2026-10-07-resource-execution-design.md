# CyberField 资源级生命周期执行设计

日期：2026-10-07。基线：CyberField `382c468`。状态：实现前设计；本轮只增加文档。

实施分解见 [执行计划](../plans/2026-10-07-resource-execution-plan.md)。此前修复及真实测试基线见 [review 验收](../acceptance/2026-10-07-review-remediation.md)。

## 1. 目标与成功标准

把依赖全进程长时间互斥的生命周期执行，逐步改为可恢复、按业务资源隔离的执行。沿用现有 core/app/adapter、PostgreSQL 和 reconcile；CyberField 负责比赛业务决策，Sysbox 负责资源依赖、驱动和拓扑收敛。

第一版明确支持单控制面进程、有界多 worker。同一比赛不同队伍能够独立推进；同队操作有顺序；同一 topology 的旧操作未确认结束前不开始冲突的新操作。一次 Sysbox 慢销毁不能占住全平台，也不能占住线程等待整个 run。

验收以行为为准：

- 注入 A 队 destroy 长时间 running，B 队激活、准备接入及收敛仍能推进。
- A→B→A、重置、归档、撤销与凭据恢复交错时不产生迟到删除或过期授权。
- 操作受理、回执落库、结果提交前后崩溃均可从持久状态恢复。
- 状态、事件、接入失效与资源簿记保持应有的事务原子性。
- 新增一个受支持的生命周期动作主要改其规则、执行步骤和测试，不需要复制一套后台重试机制。

测试环境内使用可控 barrier/clock 确认执行顺序，不以固定 sleep 作为并发正确性证据。压力数据用于制定生产 SLO；本设计不把未经测量的延迟数字当成生产承诺。

## 2. 范围与选择

选择渐进替换：先核实协议、加固数据库守卫，再持久化外部操作并统一协调入口，最后扩大 worker 并发。仅替换 mutex 会遗漏事务合法性与外部副作用；完整通用工作流引擎则增加当前业务尚未需要的机制。

保留 Assignment 的业务身份、generation 和现有历史记录。第一版不强制增加完整 environment_runs 实体表，也不引入消息中间件、通用 DAG、事件溯源或多控制面接管。计分规则分层、通用查询聚合及全量运行时能力框架作为后续独立项目，不混入本轮。

现有 API 的 URL、认证、响应字段和成功语义保持。激活的 200 表示业务选择已经提交，并不表示环境立即 ready；reset/provision 的成功保证不得无意削弱。前端第一版复用状态页面，必要的操作诊断先面向日志和运维，不先新增整套操作中心 UI。

## 3. 当前事实与必须先解决的风险

### 3.1 全局锁保护了隐藏的跨表约束

`reconcile.RunRound` 持有 operations 遍历全部记录并访问外部服务；activate、archive、provision 和 access recovery 使用同一 gate。access 内部还有全局 mutation 锁。

这些约束现在部分依赖锁而非 SQL：

- ready/failed CAS 校验 assignment.version；archive 只改变 campaign.version。
- 子网分配没有完整校验当前期望 generation 和比赛合法状态。
- ReserveLease 的地址互斥不代表先前读取的 ready/open 仍然有效。
- SavePackage 的 assignment 条件不足以独立阻止归档后缓存写入。
- provision 失败按 assignment 整体撤销，扩大并发后可能误撤销另一个请求的成功 peer。
- 批量读取的 reconcile 快照在排队后可能过期。

因此事务守卫、精确补偿和所有入口的协调必须先完成。CAS 不能撤回已经发往外部系统的 Destroy/Apply。

### 3.2 Sysbox 的现状不能由旧 YAML 推断

当前 `api/sysbox.v1.yaml` 仍描述“目标接口”、不存在的 `internal/infra/sysbox`，并写明“不轮询 run”；实际 adapter 已读取 destroy.run_id 并查询 `/v1/runs/{id}`，还执行 metadata DELETE。首先要将消费者契约更新为受测实现事实。

只读检查的相邻 Sysbox 源码：`../sysbox`，commit `2e612e313f9f0135c7bab48023d759db7f8f47f1`。这不是对部署镜像版本的证明，也未在本轮执行 Sysbox 测试。

确认的源码事实：

- keyed destroy 已实现 durable request/run/command 原子登记；同 topology、同 key、同参数可重放找回回执，metadata 删除后也可重放。
- key 格式为 `[A-Za-z0-9:_-]{1,128}`；同 key 改 unsafe 参数会冲突。
- apply 的活动 run 合并主要基于 topology/revision/inputs/unsafe；终态后重复提交可重新执行，并复用派生 run ID。不能将其当成不可变操作实例。
- CyberField 当前 Apply 不保存回执，重试重新计算 deadline；Destroy 未使用 idempotency key。
- 当前 destroy 响应缺少 run_id 或 JSON 解码失败会被当成旧版同步完成；新执行路径必须拒绝这种推断。
- run 查询 404 可能混入存储读取失败，不能证明“未受理”或“已经释放”。
- 当前 DELETE 使用 force；metadata 缺失也不证明底层资源消失。
- 首次 keyed destroy 与普通 destroy 在缺失 HCL 场景下存在能力检查差异，需要真实验证。

需明确的协议保证：受测镜像 digest/版本及 persistence backend；请求重放与参数冲突；操作身份是否不可变；404/5xx/损坏响应语义；记录保留期和备份恢复；缺失 HCL 清理；安全 metadata 删除。

Destroy 可优先利用已有保证。Apply 的响应丢失、重启和终态重放需要单独验证。若测试不满足执行模型，先在 Sysbox 增加公开协议保证并发布兼容版本，再切换 CyberField。不得用客户端猜测、读取 Sysbox 数据库或调用底层 Docker 来补协议缺口。

## 4. 关注点与权威来源

| 信息/决策 | 权威归属 |
| --- | --- |
| 比赛状态、队伍当前赛题、generation、权限、就绪截止、重试预算 | CyberField |
| 接入 lease、撤销意图、接入包和地址分配 | CyberField；数据面确认决定是否允许释放地址 |
| 某个业务动作的执行意图、重试安排、外部回执引用 | CyberField 操作记录 |
| 资源依赖、驱动、placement、HCL、provisioning、run 执行结果 | Sysbox |
| Sysbox 原始状态到应用语义的映射、协议版本适配 | CyberField Sysbox adapter |

操作状态是 CyberField 协调进度，不是第二份资源 phase。runtime phase 仍来自 Sysbox 观测。CyberField 不解析 provider 内部 state，不安排拓扑内部节点顺序；run ID 在应用层仅作为不透明引用。

## 5. 第一版执行模型

### 5.1 控制意图、操作与 CAS 分开

保留 assignments.version 作为数据库行 CAS。新增独立 intent_revision，仅在激活、暂停、重置、归档等语义意图变化时增加；观测、轮询及步骤确认不增加它。一次同 generation 的再次暂停也必须有新的意图身份，不能永久使用 `destroy:<topology>`。

按需要追加 `assignment_runtime_operations`，最小记录：

- operation_id、assignment_id、generation、topology_name、intent_revision、kind；
- 固定 revision/输入摘要、创建时固定的 deadline、不可变 request_key；
- step、operation_version、external_ref、attempts、next_attempt_at、last_error_code、created_at/updated_at；
- 完成/失败诊断及对应事件引用。

业务 kind 限于本项目实际动作。步骤枚举固定为 `pending_submit`（待发送）、`submission_unknown`（受理未知）、`waiting_run`（等待执行）、`waiting_cleanup`（等待清理）、`done`（完成）、`blocked`（需要人工处理）；未知不等于失败完成。具体约束随消费者契约测试确定，第一版不使用任意 JSON 描述工作流。

不持久化明文 WireGuard 私钥、flag、sensitive inputs 或 token 到操作表/日志。Apply 恢复所需输入从固定 revision 和可信数据重新派生；输入摘要只用于同一操作参数一致性校验。

同 topology 最多一个未解决的冲突性外部操作。新意图可以提交，但旧操作记录必须保留并结清。旧结果可以更新它自身的物理执行记录；只有 intent_revision/generation 仍匹配时才能推进当前业务状态。不能因旧 CAS 失败就忘记已经存在的外部资源。

### 5.2 分段提交与观察

每个 worker 执行一个有界步骤：

1. 获取资源作用域，锁内重新读取 assignment、campaign 及待执行操作。
2. 短事务创建/确认意图、固定请求参数和 key；提交事务。
3. 调用一次外部接口，带独立超时；不持有数据库事务。
4. 短事务持久化回执/结果/下一轮时间；需要推进业务状态时原子写事件。
5. 释放作用域，将未完成操作留到后续调度。

等待 Sysbox run 的整个生命周期不占用 worker 或进程内锁。新的 adapter 提供专用 SubmitDestroy、ObserveOperation、InspectResources、DeleteMetadata 等端口。Apply 在其幂等与身份保证验证后接入，不能用一个过于通用的 SubmitOperation 掩盖语义差异。

提交响应丢失后用原 key 和原参数恢复；不能重新生成 key/deadline。run 查询 404、未知状态、5xx 和解码失败均保持未确认。DeleteMetadata 必须以已确认的旧操作完成与资源释放为前提；新一轮同名 topology 创建前还需完成 metadata 清理。缺失 HCL 的特殊修复作为明确分支测试和审计。

### 5.3 协调粒度与所有权

第一版采用两层：campaign 读写屏障 → team 独占执行通道。team key 是 `(campaign_id, team_id)` 结构值；避免分隔字符串碰撞。

- 同一比赛不同队伍可并发。
- 同队 activate 涉及多个 assignment，天然进入同一通道；reconcile/reset/provision/grant/revoke 使用相同作用域。
- open/archive/expire 使用 campaign 写屏障，等待已在执行的有界步骤结束，阻止新的普通步骤进入；它们不等待整个 Sysbox run。
- 归档在数据库提交比赛状态、撤销意图、缓存失效和待回收意图；随后由 worker 清理所有 generation。
- 第一版不再叠加 assignment 锁。只有数据证明同队操作拥塞值得优化时，才单独设计更细粒度。
- 一层负责取得作用域；provision→grant→补偿及 reconcile→revoke 必须调用明确的已协调内层端口，不能递归加锁，不能靠隐式 context flag 绕过。
- HTTP handler 不持有业务锁；非 HTTP 调用享有相同应用边界。

协调器须支持取消等待、writer 公平性和空闲 key 回收。禁止启动 goroutine 等待 Mutex 再通过 select 伪装可取消。

同队逻辑上只有一个 active；暂停清理期间旧资源和新赛题资源可能短暂共存，沿用当前语义及配额规则。强制所有旧资源物理删除后才建不同 topology 属于额外产品策略，本轮不隐式加入。

## 6. 数据库和接入约束

资源授权、子网、lease、package 提交必须在短事务内复核 campaign 状态/窗口、active、suspend_pending、generation、intent_revision/版本及所有权。普通 ready/failed/rebuild 在归档后不得提交；cleanup 在归档后可以继续。旧 generation 用于取证的保留规则不变。

统一 SQL 加锁顺序：需要分配器时先 allocator，再 campaign、team、按 ID 排序的 assignments，再 lease/package/event。无 allocator 的事务从 campaign 开始；禁止拿到 assignment 行锁后再进入另一分配事务。现有全局子网/隧道地址分配锁仍保护短事务，不扩大到外部 I/O。

接入补偿以本次 peer_id/lease_id 为目标；故障清理不能撤销另一个请求已经成功的接入。ReserveLease、RegisterPeer、确认、包保存之间失败必须留下可重试的精确撤销意图；地址只有确认注销后才能复用。

access 的全局 mutation 锁与 operations 同步迁移；仅保留 sweep 游标和数据结构所需的短锁。恢复 worker 在注册前后验证同一 lease 的资格，归档/切题/reset 不能被重放绕过。

## 7. 代码和目录落点

保留顶层 cmd/internal/web/api/migrations/tests。建议新增文件按实际职责命名：

```text
internal/core/campaign/
  execution.go                 # 意图身份、TeamScope、转移不变式
internal/app/coordination/
  ports.go                     # 小型资源作用域契约，无业务编排、无外部依赖
internal/app/reconcile/
  candidates.go                # 候选发现，仅返回标识
  scheduler.go                 # 有界、公平、按team去重的调度
  step.go                      # 单次协调，从当前持久状态决定下一步
  runtime_ports.go              # 专用外部操作契约
  runtime_operation.go          # 业务操作记录与存储端口
  executor.go                  # 渐进缩小旧执行器职责
internal/adapter/coordination/
  coordinator.go               # 单进程、可取消的campaign/team协调
internal/adapter/postgres/
  runtime_operation_store.go    # 操作持久化与原子提交
internal/adapter/sysbox/
  operations.go                # 已验证版本的受理/观察协议
  cleanup.go                   # 资源释放确认及metadata清理
```

activate/reset/lifecycle/access/provision 保留各自业务入口。仅明确允许应用服务依赖小型 `app/coordination` 契约；禁止将架构测试放宽为 app 任意互相导入。runtime operation 类型归 reconcile 消费者端口，其他业务命令通过各自事务端口产生意图，避免依赖整个执行器包。

拆文件随职责变化完成，避免提前建立空目录或兼容别名。现有 gateway、身份、计分和纯查询 DTO 本轮保持业务行为。

## 8. 渐进迁移、回退与兼容

先交付只读观测、协议测试、SQL 守卫和未启用的新端口，再交付操作记录和同并发度的新执行器。新路径默认并发 1 验证正确性，最后在隔离环境打开多 worker。

控制器切换必须维护窗口停旧启新，禁止旧/新执行器同时消费同一实例。只追加 006 及后续迁移，禁止修改已发布的 005。

启用前盘点已有 suspend_pending、revoked leases、cleanup 和 Sysbox 未完成操作。能通过已验证公共接口认领的操作保存引用；无法确认的外部状态进入明确待处理清单，保持旧部署继续收敛或完成维护处置，不能生成新 key 盲目重放。

新执行器产生旧程序无法理解的 pending 操作后，回退旧二进制前必须排空或通过明确兼容处理器收敛。回退动作不删除操作表或恢复数据库到早于已发生副作用的快照。最安全的运行降级是同版本降低并发到 1，而非让旧程序忽略新待办。

第一版不承诺多副本、跨控制面 lease 接管或任意混合版本运行。外部幂等保留期、数据库备份和 Sysbox 备份恢复关系要在发布说明中列出。

## 9. 质量保障

- 保留现有 82 项浏览器、16 项真实 E2E 和 PostgreSQL/race 检查作为起点；新测试按风险增加。
- 新增数据库故障注入、外部响应丢失、重启恢复、同名 topology 再次暂停、allocator 耗尽及公平性测试。
- 每个状态转换有统一定义和事件语义；禁止 scattered boolean 决策不断增生。
- 日志包含 operation/assignment 关联字段和错误类别；指标只使用有限维度，不把 team、operation_id、topology 作为时间序列标签。
- 运行时接口有契约测试；删除现代路径中的“响应不认识但当成功”fallback。
- 保持 go vet/race、ESLint/Hooks、format、类型检查和分层检查。机械搬迁/格式化与语义改变分提交。
- merge 不宣称未运行的远端 CI 已通过；实施时重新核查 Gitea runner，明确实际使用的验证证据。
