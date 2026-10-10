# CyberField 当前架构

状态：当前实现。更新：2026-10-08。历史材料见 `docs/archive/`，不属于当前契约。

CyberField 管理比赛、队伍、场景版本、环境收敛和接入。内部 scoring 模块负责计分，sysbox 负责环境资源，WireGuard 数据面负责接入。Vite/React Web 是管理员与选手共同的 OAuth 门户。

当前不依赖 CTFd 计分或旧 headless dsh driver。选手通过 Web 门户、Agent API 或独立的 dsh-web 工具参与；dsh-web 不是控制面组件。

## 依赖边界

- `internal/core`：纯业务模型、不变式和决策，无 IO。
- `internal/app`：应用编排，通过端口访问外部系统。
- `internal/adapter`：HTTP、PostgreSQL、UAAA、sysbox、WireGuard 协议。
- `cmd`：配置、具名依赖装配、HTTP 服务与后台循环。不要新增与现有三层重叠的 platform/domain/infra 目录。
- `web/src/features`：唯一业务页面目录；`app` 放路由/布局；`components/ui` 为 shadcn 原语。

HTTP 构造使用 `httpapi.Dependencies`，存储端口按 campaignquery.Reader、assignmentquery.Reader、campaignquery.ParticipantReader、accesscode.Store 拆分。新 handler 应依赖它所属 feature 的端口，不能恢复通用 store 参数。HTTP 消费应用层的查询与身份契约；PostgreSQL 实现这些端口并映射数据库错误，HTTP 生产代码不得导入 postgres。读端口只提供查询，切题等写入由具名应用用例承担。

## 用户身份

用户使用 UAAA OIDC 授权码 + PKCE，或使用部署初始化的本地超级管理员；后端验证 RS256、issuer、audience、nonce 和 UserInfo subject。`users.id` UUID 是平台内部用户主键；OIDC `(issuer, subject)` 绑定该 UUID，学号只是 issuer 范围内的已验证外部属性，不能按相同学号或邮箱跨身份提供方自动合并。浏览器使用数据库中的 user 或队伍 session；写操作需要同源 Origin 和 CSRF header。Agent 和服务客户端使用限定权限的 opaque API token；观测网关复用同一认证模块。

旧密码登录、永久 admin/contestant bearer token 签发和验证已删除。新 API 凭据具备独立的有效期、scope、资源范围和撤销机制，与队伍加入凭据分开。前端只有一个 cookie/CSRF 请求策略，dashboard 的 contestant 参数只选择端点，不传递 token。

当前用户、选中队伍、会话过期由身份仓储查询。多用户比赛码不消耗，重复生成幂等、明确 reset 才换码。比赛码密文绑定 campaign ID；主密钥变更需要迁移密文，不能直接替换。

## 比赛生命周期

Campaign 冻结 `offensive` 或 `adversarial` 模式和 reset 配额。每个 finalized Match 绑定一个 Assignment、一名红席位和可选/必需的蓝席位；offensive 蓝席只读，adversarial 蓝席必需。共享环境的运行身份仍是 Assignment，授权、计分和观测以 finalized Seat 判定，不能从 `assignment.team_id` 推断权限。红席可攻击、提交当前 generation 的 flag 和按策略申请 reset；蓝席只能读取当前及已授权的历史观测并导出归档。相同 objective 跨 generation 只奖励一次。

`GET /v1/contestant/me` 为当前队伍的每个 assignment 返回可信 `seat_role` 和 `generation`。前端红蓝页面共用视觉组件，但路由和可见操作分开；后端始终重新核验席位和 generation。

`app/lifecycle.Service` 是开赛、手动归档、到期归档的唯一写入入口，规则由 core Campaign 状态机维护。`committed` 只冻结比赛配置和 assignment，不分配 Sysbox 运行资源；只有显式切换到 `open` 后收敛器才会创建环境。支持未开赛 committed 比赛直接归档，避免到期路径独有 SQL 状态规则。

状态写入使用版本 CAS；冲突后重新读取状态，不能把输掉的竞争误报为成功。截止时间已过时拒绝开赛。独立 expiry worker 只查询候选 ID，再交给同一服务复核截止时间并归档；一个失败不阻塞其他候选。

reconcile 从当前期望/观测状态推导动作。归档清理所有 generation；切题回收旧活跃环境。执行器把受理、观察、资源核验和元数据删除拆为持久步骤，不能把受理等同于清理完成。

`app/activate.Service` 负责选手切题的授权和编排。激活、旧环境停用、旧 lease 撤销标记及接入包失效在一次数据库事务内提交；数据面删除失败由已持久化的 revoked/deregistered 队列重试。切回 ready 环境会清除旧运行结果并刷新准备截止时间，保留 generation 与子网；重复激活不续期，failed 环境仍需显式 reset。

`assignments.suspend_pending` 表示旧销毁尚未确认完成。它跨重新激活、请求取消与控制面重启保留，收敛器先完成旧拓扑释放与元数据删除，再 CAS 清标记，下一轮才能重新创建。所有资源操作使用比赛屏障和队伍执行通道，候选进入通道后才单条重读，避免旧快照驱动迟到删除。

ready、failed、abandoned、destroyed 和 rebuild generation claim 与对应事件同事务提交。CAS 冲突不插事件，事件插入失败会回滚状态及相关资源簿记。脱离请求的终态/诊断操作受 5 秒超时约束。外部 Apply 后的诊断事件不具备跨系统 exactly-once 保证。

## Sysbox 协议与执行基线

所有运行端口先持久化操作意图，再分别执行受理、运行状态观察和清理。Apply 的 revision、输入摘要与 deadline 固定在 journal，重试复用原 key；敏感输入由 assignment、主密钥和原 generation 的子网记录重派生，不以明文写入 journal。首次 Apply deadline 取配置 `CYBERFIELD_APPLY_TTL` 与 assignment deadline 的较早值，重启后不重新计时。

Sysbox 提供不可变 keyed Apply、权威清理检查及缺失拓扑的持久 no-op Destroy 回执。API 与 agent 使用同一份经过验收的镜像。启动在连接数据库前核验 `cyberfield-runtime-v1` 及 `claim_replay` 等必需能力；旧服务的 404、缺失字段或不支持的能力会拒绝启动。协议见 `api/sysbox.v1.yaml`；[R1 事实基线](operations/resource-execution-baseline.md) 记录的是改造前行为。

Sysbox 仍负责拓扑内部资源编排，CyberField 负责比赛期望、操作身份与接入策略。两者均限定单实例控制/API。Sysbox API 重启后通过 `inputs_required` 请求同 key 输入补供，不能扩展为多 API 随机路由。Agent 领取任务使用固定 claim ID；回执丢失后只向同 agent/claim 重放原有效租约，不延长过期时间或增加 attempt。不同 claim、过期和终态仍受 fencing 约束，不宣称所有 provider 副作用 exactly-once。

## 接入包

- `POST /v1/contestant/assignments/{id}/provision`：显式准备接入；管理员路径去掉 contestant。
- `GET /v1/contestant/assignments/{id}/package`：只读获取已准备的包，不创建账号、签发 WireGuard 或写入数据库。
- 未准备/已失效返回 409。前端先 provision，再 GET，然后选择 wg0.conf、AGENTS.md、ZIP 下载。

`app/provision.Service` 协调校验、生成和存储。结果加密保存到 provisioned_packages，并绑定 assignment version 和比赛截止时间。切题/reset 后版本变化，撤销租约时删缓存。重复 provision 复用有效包。

provision、切题、reset、归档和后台接入恢复使用所选模式的一套协调机制。生成器返回本次创建 peer 的补偿 receipt；后续校验或保存失败只撤销该 peer，不撤销整个 assignment 的其他租约。scope 内调用显式 inner grant/revoke 端口，避免重复获取同一通道。数据库继续做版本条件写入；进程内协调不提供多副本隔离。

接入授权等原内部 HTTP 接口也纳入默认认证和权限检查。基础设施网络隔离是额外防线，不替代调用者认证。

## 持久化

- CampaignRepository：比赛读写、状态 CAS、截止候选、场景快照、加队和比赛码。
- AssignmentRepository：环境读写、reset/reconcile、事件/观测/网段；共享 assignment 扫描。
- IdentityRepository：档案、OIDC 绑定、会话、名单关系。
- ScenarioStore：不可变发布版本。
- AccessStore：访问租约，复用比赛与环境查询。
- SecurityStore：API 凭据、当前身份权限及凭据审计；TeamEnrollmentStore：可轮换的队伍登录 token 与队伍会话。
- PackageStore：加密接入包缓存。
- `assignment_runtime_operations`：固定操作身份、外部回执、重试时间和清理进度；006/007/008 逐步追加对应 schema。
- `assignment_cleanup`：归档资源清理的持久完成标记；历史成绩和环境事件仍保留。

不创建空壳通用 repository。事务跟随实际原子性边界；v2 基线发布后迁移只追加、校验和不修改。身份 v2 是明确断代：旧 schema 必须备份后清库重建，运行器只拒绝旧库，绝不自动 DROP。运行时不会修改历史场景版本。

## 验证与部署

见 [operations.md](operations.md)。浏览器测试使用 production preview，按 auth/navigation/dashboard/lifecycle/package 分组，避免 Vite 开发缓存影响测试。

## API security boundary (2026-09-17)

See [API security](design/api-security.md) for the current model and rollout checklist. All `/v1/` requests require authentication. Browser sessions and scoped opaque credentials converge on `core/identity.Principal`; API and gateway share `adapter/authentication`. Application services may share the pure `app/authorization` policy and explicitly allowed `app/coordination` contracts, but still cannot import adapters or database drivers. Assignment access grants, resets and submissions require explicit caller identity. Existing internal cleanup/reconciliation methods remain trusted orchestration, not HTTP entry points.

Agent submissions use API credentials rather than exported browser cookies. Team invitations are one-use login credentials, consumed atomically with session creation. API credential hashes and lifecycle records are separate from sessions and invitations. The contract and route-inventory tests cover the public boundary; no anonymous internal bypass is retained.

## 归档资源清理

归档只改变比赛生命周期，不代表运行资源已经回收。收敛器先确认接入撤销，再逐代销毁运行资源并删除 Sysbox workspace 元数据；全部完成后提交清理状态并释放子网。`assignment_cleanup` 持久化每个 assignment 的 pending/complete 状态；比赛列表据此同时显示“已归档”和“资源已清理”。

资源清理不使用 force；必须获得已完成的 keyed Destroy 回执和权威空资源检查，再执行普通 metadata delete。缺失 workspace 使用权威 no-op 回执，不能用单独的 404 跳过执行证据。重新激活设置的新就绪 deadline 仍受比赛结束时间限制。

## 资源级执行重构的交付边界

R2–R5 提供数据库行锁守卫、intent/suspend revision、有界 Sysbox 端口、持久操作步骤及精确 peer 补偿。R6 统一比赛屏障与队伍执行通道；每队最多一个候选在途，队伍之间公平轮转，worker 数可配置为 1–64。作用域内单条重读及有界步骤防止候选快照过期和慢操作占满 worker。

现代收敛先恢复所有 generation 的未决操作。已确认失败的 Apply 按业务预算先提交新 generation/intent，再原子交接旧实例清理；未知受理不会换 key 或增加 generation。断言失败保持原来的失败语义，不消耗自动重建预算。现代 reset 在同一队伍通道内拒绝待完成暂停、未决操作和未清理失败资源。

所有 worker 数量使用同一个持久执行器；默认单 worker，支持 1–64。已移除执行模式开关和旧阻塞执行路径，不提供自动兼容回退。故障时使用同版本降并发、保留 journal 恢复。历史 R2–R7 验收保留当时版本边界，最新发布结果见[单路径验收](operations/runtime-consolidation-acceptance.md)，运维步骤见[操作说明](operations/resource-execution-rollout.md)。

resource-exporter 的独立 `/runtime-metrics` 以有界查询输出 journal 积压、最老年龄、诊断及退避数量。标签只包含固定 intent/status，不包含用户、队伍、assignment、输入或错误文本。数据库不可用返回 503；Prometheus 为不可用、失败/阻塞和长时间未决配置告警。见[运行指标](operations/runtime-metrics.md)。


## 观测源与持久消费者

固定版本的 Tetragon 进程内 exporter 是 `campaigns/observations` 的唯一 writer。
`observationsource` 在落盘前核验事件主体的 Docker 完整 ID、`sysbox.topology` 与必要的
namespace 身份；`observationarchive` 发布单调 manifest 水位及稳定 event ID。
构建工具从本仓库复制这两个规范实现到固定上游树，不维护另一份存储实现，也不让
Sysbox 承担传感器职责。没有第二套源 WAL、归档复制或旧实时捕获回退路径。

`cyberfield-obs` 和 process-exporter 只读同一已提交归档。前者负责 Loki 投递和数据库
引用，Loki 状态写入独立 `observation-consumers/loki`；后者在专用状态卷中原子保存
进程集合与游标。消费端故障可以从各自游标恢复，不阻塞仍在运行的 sensor。
历史 sidecar 的只读导入保留已有进度，不恢复历史 writer。

源端可用必须包含真实 perf reader 已启动，不能仅依赖订阅建立或消费者存活。
传感器停机、内核/订阅队列溢出以及归档首次提交前的丢失仍不受持久交付保证覆盖。
当前目录、水位发布和归属缓存约束见[源端契约](design/2026-10-07-source-delivery-contract.md)，
消费与备份语义见[观测交付](design/observation-delivery.md)。
