# 身份与凭据归并：复核与实施计划

状态：已完成静态复核与范围规划，尚未修改认证代码。基线 `87768b26`，2026-11-16。PR：尚未创建。使用 writing-plans 方法按可独立验收的改动拆分，实施时每批先写失败回归，再实现和运行相关检查。

## 目标

统一入口、名称、权限目录与 API 服务凭据管理，复用现有认证与存储，不重写登录系统，不合并所有秘密的生命周期。为独立分析模块和 B 榜提供受限服务身份基础。

## 已核实差距

| 现状与证据 | 判断 | 改动 |
| --- | --- | --- |
| `adapter/authentication/authentication.go` 已统一 session、API bearer、internal bearer | 底层并非三套重复认证系统 | 保留认证入口、cookie/CSRF 和现有 token 格式 |
| `app/authorization/policy.go` 有 action 常量；签发白名单又在 `postgres/api_credentials.go`，HTTP/UI 有用途判断 | 有必要的层级复核，但描述与准入规则可能漂移 | 共享纯权限目录描述用途、主体、范围、可签发性；数据库仍复核当前事实 |
| `SecurityStore.List/Revoke` 按 issuer 筛选 | 现有接口不是管理员全局凭据中心 | 保留我的凭据语义，新增显式管理查询/撤销用例，不直接移除 issuer 条件 |
| service Create 要求空 Bounds，仅允许 scenario/e2e scope；HTTP service 输入无 campaign 范围 | B 榜比赛级身份不能直接签发 | 扩展受限服务凭据输入与白名单，未知权限默认拒绝 |
| service Authenticate 查询签发者角色，但该分支未直接查询 `users.status`；Create 的 service 分支同样主要检查 role | 存在账号状态一致性核查点，尚未用数据库实验证实完整停用路径 | 先测试暂停/降权/恢复与凭据状态，确认是否已由其他事务撤销；再补缺失校验，不直接宣称已发生越权 |
| `AgentCredentials` 只展示名称、到期及撤销；用途 props 区分提交/导出 | 实际 scope/范围/generation 不直观 | 用统一 DTO 和凭据列表组件展示实际授权，不靠名称推断权限 |
| 邀请、报名码、team token、session、API token、WG lease 分属不同接口 | 不同生命周期是正确边界 | 统一导航和操作文案，保留各自事务与撤销路径 |
| `invitations.go` 重置队伍凭据会撤销 token/session/API 凭据并签发邀请 | 不能与单纯撤销 session 或单个 token 合并为同一个操作 | 明示影响范围，保留确认和审计 |
| 内部身份由 `adapter/serviceidentity` 的受保护文件承载；归档下载是任务级凭据 | 不适合普通 API token CRUD | 仅提供运维说明/非敏感状态，不在浏览器枚举秘密或迁移密钥 |
| `batch_invitations.go` 与前端 invitation-export 已存在正式批量导出 | ongoing 一次性数据库脚本不是产品缺失 | 日常使用正式功能，脚本仅保留为待评估特殊恢复候选，不纳入本次实现 |

本轮为静态核查，没有声称数据库、并发、浏览器或线上身份行为已验证。

## 管理结构

平台“身份与访问”统一入口，下设用户与角色、注册邀请、API/服务凭据及安全操作记录。先聚合现有页面与事件查询，不新造统一 IAM 或把所有历史事件迁移到一张表。

比赛“参与与访问”提供队伍激活、报名码、会话/凭据重置，以及比赛服务接入。比赛配置只选择受授权服务身份和用途；不要另造 B 榜专用 token 页面。

选手环境保留创建提交/导出凭据的快捷入口。统一列表显示：类型、主体、用途/scopes、比赛、环境、generation、签发者、有效期及状态。token 原文仅签发时显示；摘要、源登录凭据指纹和内部私密标识不进入公共列表 DTO。

凭据状态不能只由 revoked_at/expires_at 决定。展示时区分已撤销、已过期和因账号/代次/席位失效；有界批量读取相关状态，避免逐条 N+1。没有实测数据时不增加“最后使用时间”假字段。

### 推荐权限边界（需确认后实施）

- 普通用户继续只能管理自己签发、当前可授权范围内的 API 凭据。
- 管理员可以管理比赛范围的外部服务凭据；跨管理员签发的凭据管理走显式管理操作并重新核验当前管理员资格。
- 超级管理员负责全局服务凭据及管理员角色。是否允许普通管理员全局查看参赛者 API 元数据需单独确定；第一版不授予批量撤销所有玩家 token 的能力。
- 普通管理员会话不能因为具有管理能力就向 B 榜写入扣减比例，写接口仍要求受授权 Service。
- 服务读/写 scope 独立定义，默认分开签发；同一 token 组合两项权限可以作为明确的配置能力，但必须逐项满足授权，不自动组合。
- campaign service scope 为空视为配置错误，不退化为全局授权。现有 scenario/e2e 服务保留各自历史约束，不被统一模板意外扩大。

## 后端范围

复用 `api_credentials`、`security_events`、现有 session 与摘要存储。身份、用途与 scope 目录不是可编程策略引擎：不做任意角色、用户自定义规则或复杂继承。

建议新增 `core/identity` 下的纯权限描述/签发组合校验（或其他独立 core 包）；现有 `app/authorization` 引用它。新的凭据管理 app 用例定义窄 repository，不通过跨 app import 调用其他用例，避免违反 architecture tests。

| 位置 | 变更 |
| --- | --- |
| `internal/core/identity`、`internal/app/authorization` | 主体/用途/范围目录，显式管理 action 与受限 service action |
| `internal/app/credentials` | 我的凭据与管理用例分开，签发、轮换、撤销及列表输入明确 |
| `internal/adapter/postgres/api_credentials.go` | 管理范围查询、当前资格复核、签发 scope 白名单、撤销事务；可按职责拆文件但保留 Repository 合约 |
| `internal/adapter/httpapi/credentials.go`、`server.go` | 公共安全 DTO、分页/过滤、显式管理端点、既有接口保持原语义 |
| `services/match/api/sysfield.v1.yaml` | 增量 schema、管理路由与权限说明；双向路由 parity |
| `apps/match/src/features/platform` | 身份与访问入口、服务凭据列表/签发/撤销 |
| `apps/match/src/features/contestant/agent-credentials.tsx` | 复用统一列表和实际 scope/范围显示，保留选手快捷操作 |
| `apps/match/src/features/participants`、`features/auth` | 导航与撤销影响文案，不改邀请/登录业务语义 |

确需增加字段/索引才新增迁移，编号按实施时当前链末尾选择。不得为统一页面重写已发布 SQL 或更改现有 token 前缀。

## 可分 PR 的实施顺序

### I1：权限矩阵与账号状态回归

- [ ] 梳理每个 action 的允许主体、范围与签发方式，写入纯目录；现有特殊 e2e/internal 规则不自动泛化。
- [ ] 为 service 的签发者暂停、降权、已撤销/过期凭据、团队 scope 和普通浏览器管理入口编写真实数据库回归；先展示当前行为再修复不一致。
- [ ] 检验暂停账号是否已有批量撤销行为，避免加入恢复后自动复活旧 token 的副作用。状态校验仅能拒绝，不能重新签发或解除 revoked_at。
- [ ] 新目录只描述权限，不取代事务内角色/席位/代次复核。认证通过不等于所有请求得到授权。

验收：`policy_test.go`、credentials/security 数据库测试、共享 authentication 与 gateway 拒绝矩阵。文案/目录与实际拒绝行为一致，旧 player 权限不扩大。

### I2：显式 API/服务凭据管理

- [ ] 我的凭据接口继续按 issuer 查询/撤销；新增显式管理端点与用例，管理员权限每次重新核验。
- [ ] 列表使用稳定分页、kind/campaign/status 过滤，返回安全元数据 DTO；不过滤掉已撤销条目以便追溯，但默认可显示有效项。
- [ ] 管理撤销保留 actor、target credential ID、范围与操作原因；审计和撤销同事务。重复撤销返回一致状态，不改变历史签发事实。
- [ ] 签发原文只返回一次，列表不可恢复 token。管理页面不展示 token hash、source_login_credential 或内部密钥。
- [ ] 固定新写路径的撤销竞态：接收扣减时与撤销事务使用明确锁顺序复核；先接受的操作有效，先撤销的操作拒绝。不要承诺可以撤销已经完成的请求。

验收：两位管理员管理同场服务 token、普通管理员对全局凭据拒绝、用户跨 issuer 拒绝、分页不泄露、撤销审计失败回滚。业务重置与网络 peer 撤销不调用该 CRUD 替代。

### I3：受限服务接入与凭据轮换

- [ ] 为服务凭据增加明确 campaign 范围，校验比赛存在、服务主体和具体 scopes；只有管理员可签发。
- [ ] 稳定 service subject/publisher identity 与 token ID 分开，重新签发 token 不改目标指令版本。定义服务身份的管理归属，避免把可自由填写的显示名称当作权威发布方。
- [ ] 轮换使用“新签发 → 部署切换 → 撤销旧 token”；列表显示两条记录，不自动替换秘密，不要求新旧凭据同时切换。
- [ ] B 榜 scope 只有在 B handler 和权限测试交付后才允许实际签发；不能先做一个没有业务验证的通用 wildcard token。
- [ ] 分析读取 scope 的范围单独确认：是否全比赛、是否含 admin-only、历史/退休代次、比赛结束后可读范围。现有蓝队与导出 chunk 重新授权语义保持不变。

验收：campaign 不能为空；跨场、任意 assignment、错误 generation 拒绝；token 轮换不重置 publisher 版本；旧 e2e/scenario 服务不回归。读取和扣减各自无权限时明确拒绝；组合 token 只有两项显式授权都有效才可执行各自操作。

### I4：统一管理页面与命名

- [ ] 在 platform 增加身份与访问导航，使用现有用户/角色页面，服务凭据与个人凭据分区，角色管理仍保留超级管理员边界。
- [ ] 比赛页增加服务接入视图，复用同一组件按 campaign 过滤；B 榜只选择发布方，不创建第二套签发界面。
- [ ] 选手环境使用共享凭据元数据组件，标题描述实际用途；原文显示、复制和下载仅在签发成功的一次性界面。
- [ ] 将“撤销 session”“重置队伍登录凭据”“撤销 API 凭据”“撤销网络接入”分别命名并解释影响，不提供模糊的全部撤销。
- [ ] 身份/比赛切换 key 隔离、错误/空/过期状态与确认弹窗浏览器回归。

验收：不依赖凭据名称判断 scope，不显示非授权范围，账号切换无旧列表串页；B 写 token 不自动生成读取能力。

## 与现有 ongoing 的依赖

推荐顺序：I1 → I2 → I3 与 B 榜上下文/指令 PR 联动 → B 核心计算/worker → I4 与双榜 UI → 外部分析联调。

- [A/B 实施计划](ab-implementation-plan.md)：凭据签发/撤销/管理 UI 由 I1–I4 共用，B 模块只负责发布方业务授权、target/版本/接收窗口和重算。避免重复 token 表、页面和撤销接口。
- [质量与架构改进](review-remediation.md)：本次新增权限、scope 和 B 接口补契约测试；新增并发跑 race。CI race/静态检查可独立推进，OpenAPI 全量生成、reset 策略提取、缓存与 gateway 搬迁不作为本次前置条件。
- [邀请导出草案](invitation-export.md)：正式多选导出已在当前代码实现；先确认一次性 DB 工具是否还有特殊用途。无需再次实现日常邀请导出，不把直接数据库脚本接到凭据中心。

## 验证顺序与完成条件

先按 PR 的具体用例做聚焦测试，再运行对应层检查：

```sh
cd services/match
go test ./internal/app/authorization ./internal/app/credentials ./internal/adapter/authentication ./internal/adapter/httpapi -count=1
go test ./tests/architecture/... ./tests/contract/... -count=1
```

回到根目录：`make test-db`（必须真正执行数据库测试）、新增并发部分的 `go test -race`/`GOFLAGS=-race make test-db`，以及改动涉及的构建、静态检查与浏览器测试。最终按贡献指南执行 `make build`、`make check`、`make test-unit`、Python tests 和 match production-preview browser suite；不运行未知实例的真实数据面清理。

完成条件：普通用户能力不变；服务凭据受限且可运维；管理权限显式而非删除 issuer 条件；所有敏感写与审计原子提交；B 榜没有第二套 token 管理；文档明确哪些是已实现功能。完成后更新核心指南/CHANGELOG 并删除过程任务。

## 已确认权限与剩余边界

1. 已确认：管理员可以管理其他管理员创建的比赛级服务凭据，范围仅限已授权的比赛服务，完整审计。
2. 全局服务凭据由超级管理员管理；是否需要管理员只读可见另定。
3. 同一分析 token 可组合读写 scope，但默认拆开。整场遥测读取属于新增权限，已确认包含本场保留的历史、退休和 admin-only 遥测，普通蓝队权限不变，随 PR 2 实现，不直接绕过现有 gateway。
4. 是否需要将自动服务生命周期从签发人的账号状态解耦。第一版建议沿用当前签发管理员授权来源并补全状态检查；机构级 service ownership 以后另议。

## 当前实施进度（2026-11-16）

分支：`feat/service-credentials-pr1`。首批后端实现，准备提交 PR，不能视为已发布。

已实现：

- service 签发的纯权限组合校验；全局签发要求 super_admin，比赛范围验证存在性；现有 scenario/e2e 白名单保留，未来 B/分析 scope 尚不签发。
- service 签发及认证检查签发管理员 approved 状态；旧个人撤销 service 入口也复核当前管理层级，避免跨入口绕过。
- 显式 `GET /v1/platform/service-credentials` 元数据分页，普通管理员必须指定比赛，超级管理员可查询所有服务；个人列表/撤销仍保留 issuer 限定。
- 显式 `POST /v1/platform/service-credentials/{credential_id}/revoke` 跨签发者撤销；要求理由，撤销与审计同事务，重复撤销不重复写管理审计。
- 追加迁移 `034_service_credential_audit.sql` 保存审计 metadata，同步 checksum 和 OpenAPI。

限制：比赛范围只是凭据授权基础，当前 scenario 端点部分使用空资源范围，因此限定比赛的 scenario token 不代表已有可用的比赛分析接入。整场只读遥测和 B 榜写 scope 必须随对应 handler、授权测试一起交付。管理 UI、真实分析模块接入及 B 榜尚未实现；权限目录目前仅覆盖 service 可签发组合，不是全平台权限目录。

验证：先复现普通管理员全局签发，以及旧个人撤销端点绕过全局管理层级的数据库失败用例，再修复。聚焦测试、OpenAPI/架构测试、完整 `go test ./...`、`go vet ./...`、真实 `make test-db` 与 `GOFLAGS=-race make test-db` 通过。完整测试首次受到沙箱监听权限限制，允许本地监听后重跑通过。独立审查代理未收到可见任务正文，未产生有效独立审查结论。未运行前端、生产部署或真实数据面验收。
