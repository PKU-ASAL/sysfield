# 资源级生命周期执行实施计划

> Historical implementation plan. R1–R7 were delivered and merged in CyberField
> #39–#45 with Sysbox #43. Original checkboxes are planning history, not the
> current backlog. See resource-execution-acceptance.md and the runtime
> consolidation plan for verified outcomes and subsequent scope.

> 执行方式：按 PR 逐项使用 TDD、独立 review 和集成验证；并行任务使用独立 worktree。每个任务先证明旧行为/门禁失败，再实现并验证。遵循现有 AGENTS.md，不在同一宿主并行运行真实数据面 E2E。

**Goal:** 让不同队伍独立推进生命周期操作，在取消、重启和外部响应不确定时保持恢复与资源安全。

**Architecture:** 保留模块化单体和 core/app/adapter。采用比赛屏障、队伍执行通道和持久化的有界执行步骤，继续让 Sysbox 负责资源编排。

**Tech Stack:** Go 1.26、PostgreSQL 16、现有 Sysbox HTTP API、WireGuard；React 18/Vite 的现有 API 消费行为保持。

**设计依据：**[资源级执行设计](../design/2026-10-07-resource-execution-design.md)。基线 `382c468`。本文件只规划，未开始代码修改。

## 全局约束

- 单控制面，有界 worker；不把进程内协调宣称为跨副本隔离。
- API URL/认证/JSON/成功语义兼容；不要求先实现新的异步 UI。
- 保留失败需 reset、同 generation 暂停恢复、旧 reset generation 取证、归档保留历史等规则。
- SQL/外部调用分开；状态、事件及必要资源簿记在同一事务。
- 现有 allocator 短事务锁保留；普通业务锁不跨整个外部 run 生命周期。
- 迁移只追加，从当前最大编号之后分配，实施时重新确认；不能修改 001–005。
- 敏感输入、flag、私钥、token 不进入新操作表或诊断日志。
- 协议未经真实版本验证，不启用新的并发执行模式；apply 与 destroy 分别验收。
- 机械格式化与语义调整分提交；不顺手重写计分和查询服务。

## 阶段与依赖

```mermaid
flowchart LR
    R1[R1 基线与协议证据] --> R2[R2 规则与数据库守卫]
    R1 --> R3[R3 Sysbox 有界操作端口]
    R2 --> R4[R4 持久操作与单步恢复]
    R3 --> R4
    R2 --> R5[R5 统一作用域与精确补偿]
    R4 --> R6[R6 资源调度与接入恢复并发]
    R5 --> R6
    R6 --> R7[R7 全链路验收与切换]
```

R1 为共同准备；R2/R3 可以并行，R4/R5 按契约对齐后可以并行。R6、R7 串行集成。R1 若发现 Sysbox 缺少必要协议保证，R3/R4/R6 等待对应 Sysbox 发布证据；R2 和单元测试准备可继续。

七个 PR 是审查边界，不是七个同时开发的分支。首轮建议最多两条实现线加一名集成/review 负责人。

## R1：执行基线、状态盘点与消费者协议事实

**目标：**在不改变运行行为的情况下确定性能、恢复边界及受测协议。

**文件：**
- 修改 `api/sysbox.v1.yaml`、`tests/contract/sysbox_contract_test.go`、`docs/architecture.md`。
- 新增 `docs/archive/acceptance/resource-execution-baseline.md`、`internal/app/reconcile/isolation_test.go`、`internal/app/reconcile/benchmark_test.go`。
- 在 `internal/adapter/sysbox/client_test.go`、`internal/adapter/sysbox/release_test.go` 扩充现有协议场景。

**步骤：**
- [ ] 记录当前 CyberField、Sysbox 源码 SHA、实际运行镜像 digest、Sysbox persistence backend，明确源码实现与部署保证的区别。
- [ ] 为当前全局锁建立可控阻塞基线：A 队 Destroy 卡在 channel 时，B 队操作会等待；保存观测结果，不把现状测试写成永久期望。
- [ ] 基准覆盖 1/10/50 个队伍、固定并发输入及一个慢队伍；输出队伍等待、外部调用耗时、单轮耗时与尾延迟。使用替身跑可重复基准，真实环境另记样本，不混淆。
- [ ] 将实际消费的 run 查询、metadata 删除、资源清单及受理响应写入 Sysbox consumer contract，删除“未实现目标接口”等与当前实现冲突的陈述。
- [ ] 在专用 Sysbox 实例执行 destroy 的原 key 重放、参数冲突、响应丢失、重启、缺失 HCL、metadata 已删及存储失败测试。
- [ ] 单独验证 apply 活跃合并、终态重放、响应丢失和重启后的操作身份；记录已证明的语义。为不能安全恢复的组合提出具体 Sysbox 协议验收要求。
- [ ] 固定原有 HTTP 成功语义和 reset/provision 行为，建立后续兼容性清单。

**命令：**`go test ./tests/contract ./internal/adapter/sysbox -count=1`；`go test ./internal/app/reconcile -run '^$' -bench 'Benchmark.*Reconcile' -benchmem`。真实协议用例在隔离实例运行，报告中同时记录命令、版本与结果。

**通过门槛：**明确每种操作的受理、完成、未知和恢复语义；无凭据泄漏；基准可复现。若旧版本返回损坏/无回执响应，必须明确为不支持新模式，不能归为成功。

## R2：生命周期规则和数据库提交守卫

**目标：**让跨表不变式在移除全局锁之前可独立成立。

**文件：**
- 新增 `internal/core/campaign/execution.go`、`execution_test.go`。
- 修改 `internal/app/activate/service.go`、`internal/app/reset/reset.go`、`internal/app/lifecycle/service.go` 中实际需要共享的转移规则。
- 修改 `internal/adapter/postgres/{assignment_store,activation_store,campaign_state_store,subnet_allocation_store,access_store,package_store,reader}.go`。
- 新增 `internal/adapter/postgres/lifecycle_guards_test.go`；必要的 intent_revision 迁移及 checksum pin。

**共享约定：**generation 标识资源代次；intent_revision 标识业务期望变更；assignment.version 和操作自身 version 分别承担行 CAS。TeamScope 使用 campaign ID 与 team ID 两字段，不能用有歧义的连接字符串。

**步骤：**
- [ ] 先加入竞争红测：ready 读取后归档、旧代子网申请、切题后的 ReserveLease、归档后的 SavePackage、旧结果跨 intent_revision 回写。
- [ ] 对 core 中合法转移规则建立表驱动测试，覆盖 failed 保留、ready 再激活、重复激活不续期、archive 不复活。
- [ ] 在事务内复核 campaign/active/pending/generation/intent_revision 和相关所有权；明确普通运行提交与归档清理提交的不同允许条件。
- [ ] 对 archived intent 的写入原子持久化撤销、缓存失效及 cleanup 意图；不将外部 peer 删除放入事务。
- [ ] 按设计统一 allocator → campaign → team → assignments → lease/package/event 的锁顺序，核对调用链不嵌套反向事务。
- [ ] 保留 CAS loser 无事件、事件故障全部回滚、资源未确认清理前不释放等既有保证。
- [ ] 此 PR 保留全局协调，先证明更强守卫不改变已支持行为。

**命令：**`go test ./internal/core/campaign ./internal/app/activate ./internal/app/reset ./internal/app/lifecycle -count=1`；在新建测试库运行 `go test ./internal/adapter/postgres -run 'Test.*(Guard|Archive|Allocation|Package|Activation|Atomic)' -count=1`；最后真实数据库全套。

**通过门槛：**故意绕过进程锁的数据库并发测试仍拒绝过期提交；分配耗尽与事件失败不出现半提交；锁顺序无死锁。

## R3：Sysbox 有界受理、观察与清理端口

**目标：**把“等待整个 run”改成一次受理或一次观察；保持资源执行归属 Sysbox。

**文件：**
- 新增 `internal/app/reconcile/runtime_ports.go`。
- 新增 `internal/adapter/sysbox/{operations,cleanup}.go` 及对应测试，渐进迁移 `client.go` 中相关实现。
- 更新 `api/sysbox.v1.yaml`、`tests/contract/sysbox_contract_test.go`。

**接口方向：**对 destroy 定义专用请求，包含 Topology、OperationKey、UnsafeState；回执含不透明外部引用。观察结果必须含可核验的操作归属、阶段和错误类别。Apply 使用独立端口及独立验收，不能用共同签名掩盖协议差异。

```go
// 类型属于 app/reconcile 的端口；wire JSON 与具体 run 状态映射留在 adapter。
type DestroyRequest struct {
    Topology     string
    OperationKey string
    UnsafeState  bool
}
type OperationReceipt struct { ExternalRef string }
type OperationObservation struct {
    ExternalRef, Topology, OperationKey string
    State, ErrorCode string
}
type DestroyRuntime interface {
    SubmitDestroy(context.Context, DestroyRequest) (OperationReceipt, error)
    ObserveOperation(context.Context, string) (OperationObservation, error)
}
```

实施时将 State/ErrorCode 收敛为枚举，并只映射受测协议状态；未知值保留未确认。上例定义职责，不是允许忽略错误分类的实现。

**步骤：**
- [ ] 加入现代协议严格解析红测：空 run_id、截断 JSON、查询 404、错 topology/key 均不能作为完成。
- [ ] 使用已持久化的固定 key 发送 destroy；409 为参数冲突，原 key/参数恢复受理未知，禁用无限生成新 key 重试。
- [ ] 分离一次 ObserveOperation 与内部 250ms/5min 阻塞循环，每个 HTTP 调用独立受 ctx/timeout 限制。
- [ ] 分离资源检查和 metadata 删除，建立 missing HCL/遗失 workspace/资源仍存在/操作未完成的完整矩阵。
- [ ] 根据 R1 验证结果接入 apply：固定参数与 deadline，要求可以区分本次提交和历史终态。若需要 Sysbox 改协议，先完成其测试和发布，不能启用不安全近似。
- [ ] 新执行器只使用已验证能力。旧兼容路径明确隔离，并在 R7 后按支持版本策略移除；禁止自动把无法解码的新响应降级为旧版成功。

**通过门槛：**受理操作不等待整个 run；相同请求重放不重复危险副作用；未知回执/查询失败均无法释放资源或启动冲突的新实例。不同 topology 可独立推进。

## R4：持久操作记录与单步恢复

**目标：**让每个外部动作可跨取消和进程重启恢复；先以单 worker 验证。

**文件：**
- 新增 `internal/app/reconcile/{runtime_operation,step}.go` 和测试。
- 新增 `internal/adapter/postgres/runtime_operation_store.go`、`runtime_operation_store_test.go`。
- 追加操作表迁移，修改 `migrate.go` checksum 和相关原子提交实现。
- 渐进缩小 `executor.go`，保留普通 diagnostic events 的语义。

**步骤：**
- [ ] 测试先覆盖每个崩溃点：意图提交前后、外部受理后回执落库前、run 完成后状态提交前、metadata 删除后清理确认前。
- [ ] 建立固定 key、参数快照摘要、外部引用、步骤/版本、重试时间、诊断字段；同 topology 禁止多个冲突性未决操作。
- [ ] 意图记录与业务状态/事件按不变式原子提交；输入从可信 revision/assignment 重新派生，不持久化明文秘密。
- [ ] 将 `suspend_pending`、归档 cleanup 等映射为明确待办。旧标记在兼容阶段保留，定义唯一写入来源，不能两套状态机各自决定。
- [ ] 单步执行产生“继续、延后、完成、阻塞待处理”之一；延后释放 worker。重试有退避/上限诊断且保留未完成意图，不因重试预算耗尽伪装资源已清理。
- [ ] 旧结果只推进自身操作记录；当前业务状态必须匹配 intent_revision/generation。新意图不能丢弃旧物理副作用。
- [ ] 以单 worker 跑既有完整流程，确认功能等价后才进入并发阶段。

**通过门槛：**重启后只依赖 PostgreSQL 和 Sysbox 公共接口即可恢复；同 generation 多次暂停使用不同 key；受理未知的 replay 使用同 key；迁移/备份不泄漏敏感输入。

## R5：应用作用域、入口统一与精确接入补偿

**目标：**明确一层负责协调，移除 handler 锁及嵌套自重入风险。

**文件：**
- 新增 `internal/app/coordination/ports.go`、`internal/adapter/coordination/coordinator.go` 及取消/公平性测试。
- 修改 `activate`、`reset`、`lifecycle`、`provision`、`access` 的服务边界和端口。
- 修改 `internal/adapter/httpapi/{reset,access,package,server}.go`、`cmd/cyberfieldd/main.go`。
- 修改 `postgres/access_store.go`、`package_store.go` 中本次 peer/lease 的确认与精确撤销接口。
- 更新 `tests/architecture/boundaries_test.go`，只允许依赖小型 coordination 契约。

**步骤：**
- [ ] 明确公共应用入口与内部受信执行端口；用户操作核验 principal，后台 cleanup/expiry 不伪造管理员身份。
- [ ] 写取消等待红测，确保取消后不会在未来拿到锁并执行；验证 writer 公平性和空闲 key 不持续积累。
- [ ] 实现 campaign 读写屏障、team 通道；保留全局模式仅用于过渡验证，全应用统一模式，不能不同服务混用。
- [ ] 梳理 provision→grant→compensate、reconcile→revoke、reset→revocation 的嵌套调用，统一由外层持有作用域；内层端口命名和构造方式明确，禁止 context 标记隐式跳过。
- [ ] 把补偿目标改成此次 reservation/peer/lease；两请求交错失败不撤销成功请求。
- [ ] RegisterPeer 响应丢失和 SavePackage 失败都留下可恢复的精确撤销；未确认注销不释放地址。
- [ ] 将 HTTP 中持锁逻辑收回应用边界，所有调用者使用相同保障。

**通过门槛：**双重 provision、取消、撤销恢复等交错下无死锁、无错撤销；API 授权和原成功语义不退化；切换模式时没有两套不互斥的执行路径。

## R6：有界公平调度与 access worker 资源并发

**目标：**在已有持久恢复/协调保障上，让不同队伍真正并行。

**文件：**
- 新增 `internal/app/reconcile/{candidates,scheduler}.go` 及测试。
- 修改 `loop.go`、`ports.go`、`postgres/assignment_store.go`，提供候选 ID 与锁内单记录读取。
- 修改 `internal/app/access/{grant,revoke,recovery,reset_revocation}.go`、`postgres/access_recovery.go`、`reset_access.go`。
- 修改 `cmd/cyberfieldd/main.go` 配置与后台 worker 装配，新增配置测试。

**步骤：**
- [ ] 加入目标隔离红测：A 外部操作保持 running，B 在通道空闲时可激活/准备接入；相同 team 不重叠。
- [ ] 候选发现仅提供 ID；worker 获取作用域后重读当前状态，不能执行排队前快照。
- [ ] 有界 worker、队伍去重、公平队列；新 tick 合并提示，不无限创建 goroutine/堆积轮次。
- [ ] 等待中的 run 到 next_attempt_at 再观察，释放通道与 worker；整个轮次不再持全局 gate。
- [ ] 移除 access 全局 mutation 的业务串行化，恢复/撤销/过期走同一资源协调；游标及队列元数据保留短锁。
- [ ] 重做 orphan 判定的快照语义，将依法保留的旧 generation 纳入所属资源集合，保留“仅报告、不自动删除未知资源”的现行规则。
- [ ] 并发从 1、2 到 4 做阶梯验证；以队伍数/操作耗时基线检查收益和数据库锁等待，禁止仅以 worker 数增加宣称性能提升。

**通过门槛：**在可控测试中，A 卡在异步 run 不阻止 B 完成操作；没有队伍饥饿；待锁取消无迟到副作用；goroutine/队列/协调 key 数量随负载恢复，不随累计请求无限增长。

## R7：运行观测、完整验收、切换与删除过渡路径

**文件：**
- 新增/扩展 `tests/e2e/test_lifecycle_isolation.py`、`tests/e2e/harness` 中必要的故障控制。
- 更新 `Makefile`、`.gitea/workflows/test.yaml`（同一数据面宿主串行）。
- 更新 `docs/architecture.md`、`docs/operations.md`、`docs/operations/state-and-recovery.md`、`AGENTS.md`；新增迁移与验收记录。
- 删除已不用的 `Coordinate(sync.Locker)`、`DestroySynchronous` 和现代路径兼容 fallback；在支持窗口内必须保留的旧路径明确范围与移除条件。

**步骤：**
- [ ] 增加有限维度的等待/步骤耗时、队伍队列长度、未知受理数、重试和补偿失败观测；日志用关联 ID，指标不用无限基数标签。
- [ ] 完成下方交错矩阵的单元/数据库验证及受测 Sysbox 镜像协议验证。
- [ ] 在隔离实例验证旧数据升级、新操作中断恢复、受控停旧启新和降并发回退；旧二进制回退必须先排空其不理解的操作。
- [ ] 真实 E2E 验证同比赛跨队隔离、快速切题、归档竞争、peer 恢复、Loki/备份恢复；VM 专项单独使用明确启用环境，未执行不能记为通过。
- [ ] 运行完整 Go/数据库/race/前端/Python 门禁，确认 API 兼容与查询投影没有引入另一套生命周期决定。
- [ ] 对比 R1 基线，记录实际收益、仍存在的共享 Sysbox/WireGuard 瓶颈和支持边界。
- [ ] 独立 review 后按依赖创建/更新 PR、合并，最终 main 再确认代码与已验证提交一致；文档列出真实通过、跳过和阻塞项。

## 必测交错与责任归属

| 场景 | 必须成立 | 主要测试层 |
| --- | --- | --- |
| 候选枚举后切题/reset/archive | 锁内重读后放弃旧决定，不发旧副作用 | reconcile + PostgreSQL |
| Destroy 受理后响应丢失 | 同 key 找回回执，不生成新破坏性请求 | Sysbox 契约 + 恢复 |
| Apply 受理未知、终态后重放 | 区分旧执行，遵守受测恢复协议 | Sysbox 契约 |
| 同 generation A→B→A 再暂停 | 新操作 key；旧销毁不能影响恢复实例 | 单步 + 真实 E2E |
| grant 读 ready 后归档/切题 | ReserveLease/确认拒绝过期授权 | PostgreSQL |
| peer 注册成功但响应丢失 | 精确撤销可恢复；地址不提前复用 | access + E2E |
| 两次 provision，其中一次失败 | 不撤销成功请求的 peer/package | 应用 + PostgreSQL |
| recovery 与 revoke/reset 交错 | 已撤销/旧代 peer 最终不可复活 | access + E2E |
| archive 与 ready/failed/rebuild 交错 | 普通提交被拒；cleanup 继续 | PostgreSQL + core |
| A 慢运行、B 正常请求 | B 独立推进；单资源仍严格有序 | 调度 + E2E |
| 等待通道时取消 | 取消后不执行迟到修改、不泄漏锁 | coordination race |
| event INSERT 失败/allocator 耗尽 | 无半状态、半事件或错误释放 | PostgreSQL |
| metadata 丢失/资源查询失败 | 未确认不等于已释放 | Sysbox 契约 |
| 备份恢复含未完成操作 | 恢复原意图/key，不能重复发放或跳过清理 | 真实恢复 E2E |

## 验证命令与停止条件

基础命令：`go test ./... -count=1`、`go vet ./...`、受影响包 `go test -race`、`make test-db`、`make check`、`npm --prefix web run test:browser`、`python3 -m pytest tests/python tests/e2e/unit -q`。真实 flow/access/observability/recovery 和新增隔离套件在同宿主串行执行。

PostgreSQL 全套使用新建的一次性数据库；现有身份 fixture 不能假设反复复用同库仍无污染。未配置数据库而 skip 不算通过。当前远端 runner 在上轮验收时不可用，实施时先复核；不得伪造 CI 成功。

以下任一出现，停止扩大并发并修复对应前置：无法确认 Sysbox 镜像能力；同 key 产生额外执行；apply 实例身份不明确；查询失败被当成清理完成；有旧结果跨意图发布接入；SQL 锁顺序形成环路；旧/新 worker 同时运行；恢复依赖丢失的内存状态。

## 并行文件归属与合并纪律

| 工作线 | 独占内容 | 交叉文件处理 |
| --- | --- | --- |
| 规则/存储（R2） | core 规则、SQL 守卫、迁移 | 先公布 TeamScope/intent_revision 语义 |
| 协议（R3） | Sysbox adapter、consumer contract、协议测试 | 不修改调度器，向 R4 提供明确端口 |
| 恢复（R4） | operation store、step、executor | 迁移编号由集成负责人顺序分配 |
| 作用域（R5） | coordination、access/provision 服务边界 | executor 只由 R4 修改，revoke 端口先对齐 |
| 集成（R6/R7） | loop/main/CI/最终文档 | 各线提交接口需求，由集成负责人统一装配 |

每个 PR 至少包含问题或行为基线、实现、定向验证和独立审查。后续 PR 以已合入依赖为基线；暂未合并时使用明确 stacked base。全仓格式化只在所有语义变更稳定后由单一负责人执行，本轮通常无需再次全仓格式化。

## 预计规模与收敛点

按当前依赖核查，预计影响约 25–40 个生产及测试文件；真正范围由 R1 的协议结论校正。测试和恢复验证占较大比重，代码行数不是验收目标。若需要 Sysbox 发布新保证，应单列跨仓工作量，不能计入纯 CyberField 客户端重构的承诺。

可以在 R2/R3 后停留于“守卫与协议明确、仍串行”的稳定版本；也可以在 R4/R5 后以新执行器并发 1 运行。只有完整矩阵通过且有隔离收益，才进入 R6/R7 的多 worker 默认部署。每个停留点都必须保留可部署、可诊断的系统。
