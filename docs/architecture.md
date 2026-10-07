# CyberField 当前架构

状态：当前实现。更新：2026-10-07。历史材料见 `docs/archive/`，不属于当前契约。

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

`app/lifecycle.Service` 是开赛、手动归档、到期归档的唯一写入入口，规则由 core Campaign 状态机维护。`committed` 只冻结比赛配置和 assignment，不分配 Sysbox 运行资源；只有显式切换到 `open` 后收敛器才会创建环境。支持未开赛 committed 比赛直接归档，避免到期路径独有 SQL 状态规则。

状态写入使用版本 CAS；冲突后重新读取状态，不能把输掉的竞争误报为成功。截止时间已过时拒绝开赛。独立 expiry worker 只查询候选 ID，再交给同一服务复核截止时间并归档；一个失败不阻塞其他候选。

reconcile 从当前期望/观测状态推导动作。归档清理所有 generation；切题回收旧活跃环境。Destroy adapter 等待 sysbox run 完成后，executor 才能删元数据。

`app/activate.Service` 负责选手切题的授权和编排。激活、旧环境停用、旧 lease 撤销标记及接入包失效在一次数据库事务内提交；数据面删除失败由已持久化的 revoked/deregistered 队列重试。切回 ready 环境会清除旧运行结果并刷新准备截止时间，保留 generation 与子网；重复激活不续期，failed 环境仍需显式 reset。

`assignments.suspend_pending` 表示旧销毁尚未确认完成。它跨重新激活、请求取消与控制面重启保留，收敛器先完成旧拓扑释放与元数据删除，再 CAS 清标记，下一轮才能重新创建。运行一轮收敛与生命周期操作共享单实例操作锁，避免已读取的旧状态驱动迟到删除；慢销毁会延长写操作等待时间。

ready、failed、abandoned、destroyed 和 rebuild generation claim 与对应事件同事务提交。CAS 冲突不插事件，事件插入失败会回滚状态及相关资源簿记。脱离请求的终态/诊断操作受 5 秒超时约束。外部 Apply 后的诊断事件不具备跨系统 exactly-once 保证。

## Sysbox 协议与执行基线

当前 adapter 的 Apply 只确认 HTTP 受理，Destroy 收到 run_id 时轮询完成，再删除 metadata；旧版缺失/损坏回执兼容路径仍有风险。受理、运行完成和 metadata 清理不能互相替代。实际消费者契约见 `api/sysbox.v1.yaml`，协议探针和全局锁基线见 [R1 事实基线](operations/resource-execution-baseline.md)。

R1 没有改变运行机制。扩大并发前必须先补跨表提交守卫、严格回执和外部未决操作恢复，不能把当前数据库 CAS 当作 Sysbox 副作用 fencing。Sysbox 仍负责拓扑资源编排，CyberField 负责比赛期望与接入策略。

## 接入包

- `POST /v1/contestant/assignments/{id}/provision`：显式准备接入；管理员路径去掉 contestant。
- `GET /v1/contestant/assignments/{id}/package`：只读获取已准备的包，不创建账号、签发 WireGuard 或写入数据库。
- 未准备/已失效返回 409。前端先 provision，再 GET，然后选择 wg0.conf、AGENTS.md、ZIP 下载。

`app/provision.Service` 协调校验、生成和存储。结果加密保存到 provisioned_packages，并绑定 assignment version 和比赛截止时间。切题/reset 后版本变化，撤销租约时删缓存。重复 provision 复用有效包。

当前单控制平面使用共享操作锁协调 provision、切题、reset 和归档，防止旧生成覆盖新状态；失败生成会补偿撤销接入。数据库仍做版本条件写入。部署多 API 副本前应把这一协调升级为分布式事务/租约，不应误认为进程内锁提供跨副本隔离。

接入授权等原内部 HTTP 接口也纳入默认认证和权限检查。基础设施网络隔离是额外防线，不替代调用者认证。

## 持久化

- CampaignRepository：比赛读写、状态 CAS、截止候选、场景快照、加队和比赛码。
- AssignmentRepository：环境读写、reset/reconcile、事件/观测/网段；共享 assignment 扫描。
- IdentityRepository：档案、OIDC 绑定、会话、名单关系。
- ScenarioStore：不可变发布版本。
- AccessStore：访问租约，复用比赛与环境查询。
- SecurityStore：API 凭据、当前身份权限及凭据审计；TeamEnrollmentStore：可轮换的队伍登录 token 与队伍会话。
- PackageStore：加密接入包缓存。
- `assignment_cleanup`：归档资源清理的持久完成标记；历史成绩和环境事件仍保留。

不创建空壳通用 repository。事务跟随实际原子性边界；v2 基线发布后迁移只追加、校验和不修改。身份 v2 是明确断代：旧 schema 必须备份后清库重建，运行器只拒绝旧库，绝不自动 DROP。运行时不会修改历史场景版本。

## 验证与部署

见 [operations.md](operations.md)。浏览器测试使用 production preview，按 auth/navigation/dashboard/lifecycle/package 分组，避免 Vite 开发缓存影响测试。

## API security boundary (2026-09-17)

See [API security](design/api-security.md) for the current model and rollout checklist. All `/v1/` requests require authentication. Browser sessions and scoped opaque credentials converge on `core/identity.Principal`; API and gateway share `adapter/authentication`. Application services may share the pure `app/authorization` policy, but still cannot import adapters or database drivers. Assignment access grants, resets and submissions require explicit caller identity. Existing internal cleanup/reconciliation methods remain trusted orchestration, not HTTP entry points.

Agent submissions use API credentials rather than exported browser cookies. Team invitations are one-use login credentials, consumed atomically with session creation. API credential hashes and lifecycle records are separate from sessions and invitations. The contract and route-inventory tests cover the public boundary; no anonymous internal bypass is retained.

## 归档资源清理

归档只改变比赛生命周期，不代表运行资源已经回收。收敛器继续从 assignment 状态重试每个 generation 的清理：先销毁运行资源，再删除 Sysbox workspace 元数据，最后撤销 WireGuard lease、删除接入包缓存并释放子网。`assignment_cleanup` 持久化每个 assignment 的 pending/complete 状态；比赛列表据此同时显示“已归档”和“资源已清理”。

Sysbox workspace 缺少 `field.sysbox.hcl` 时，适配器先查询资源清单。只有资源清单明确为空或 workspace 已不存在，才执行 force metadata delete；仍有资源或状态无法确认时保留 pending 并重试，避免因缺文件误删仍在运行的资源。重新激活停用赛题时会设置新的就绪 deadline，并受比赛结束时间限制。

## 资源级执行重构的交付边界

R2–R5 提供数据库行锁守卫、intent/suspend revision、有界 Sysbox 端口、持久操作步骤及精确 peer 补偿。R6 的实验装配使用同一个 campaign/team coordinator，候选在作用域内单条重读，worker 按队伍公平轮转。单步执行有超时和诊断，旧未决操作先完成，新意图不能覆盖其外部副作用。

生产仍默认 legacy 单 worker，全局操作协调不变；配置 `CYBERFIELD_RESOURCE_EXECUTION=enabled` 会在连接数据库前被拒绝。当前 Apply 的受理未知恢复与缺失 topology 的权威清理衔接未解决，实验模式不是可上线的现代控制器。完成协议前置、持久 Apply 状态及现代真实 E2E 后才能评估切换。见 [启用与回退门槛](operations/resource-execution-rollout.md) 和 [验收记录](operations/resource-execution-acceptance.md)。
