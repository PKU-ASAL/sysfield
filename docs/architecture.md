# 架构设计

sysfield 由静态主站、公开 benchmark 与比赛平台 sysfield-match 组成。sysfield-match 是单实例比赛控制面。PostgreSQL 保存比赛身份、生命周期、Match、Assignment、席位、接入、计分、重置和观测授权；Sysbox 收敛环境，WireGuard 管理接入，Tetragon 写观测归档，Loki 和 Grafana 提供查询视图。

[固定版本架构工作台](sysbox-cyberfield/README.md)用于辅助讲解，保留历史名称与代码基线，不是现行目录索引。

正式协议见 [sysfield-match OpenAPI](../services/match/api/sysfield.v1.yaml) 和 [Sysbox 契约](../services/match/api/sysbox.v1.yaml)。

## 模块边界

- `apps/website`：Astro 静态内容、中英文赛事页和首页交互演示，不依赖会话。
- `apps/benchmark`：独立评测站，复用共享评测组件和公共外壳，可独立开发和生产部署。
- `apps/match/src/app`：比赛 UI 路由、认证门禁和布局，挂载于 `/match/`。
- `apps/match/src/features`：业务页面与请求。
- `services/match/internal/core`：纯业务决策。
- `services/match/internal/app`：用例编排和端口定义。
- `services/match/internal/adapter`：HTTP、PostgreSQL 和外部协议实现。
- `services/match/cmd`：配置和依赖装配。
- `services/match/api`、`services/match/migrations`：API 契约与追加式数据库迁移。
- `packages/ui/components`、`packages/ui/design-tokens`、`packages/ui/site-shell`：共享展示，不承载业务或跨应用源码依赖。
- `packages/benchmark/schema`、`tools/benchmark-publisher`：公开评测格式与离线发布，不直接查询比赛数据库。

根 Go 模块保存赛题构建输入与测试辅助；`go.work` 将其与比赛服务模块连接。测试后端须进入 `services/match` 或使用 Makefile，根目录 `go test ./...` 不覆盖比赛服务模块。

默认合并部署中，website 托管公开页面及 `/benchmark/`、`/en/benchmark/`，评测交互由 `packages/benchmark/view` 提供。也可独立部署 benchmark，由入口将评测路径交给其服务；部署单元、公开链接和双域名模式见[应用部署](app-deployment.md)。match 仍独立挂载于 `/match/`。benchmark 组件不拥有导航、主题存储或路由；主站以 Astro React island 嵌入组件并传入语言，组件继承主站主题变量。主站赛事公告与比赛工作区有明确边界；公开演示不表示实时 Agent 状态。目录、主题、内容维护与跨应用测试见[前端指南](frontend.md)。

兼容 CLI、环境变量和持久身份不随品牌变化，统一见[命名与兼容性](compatibility.md)。

PostgreSQL 是比赛状态和持久资源操作的事实来源。生命周期状态、事件和资源簿记在同一事务中提交；CAS 失败不追加事件。

账号、报名和席位规则统一见[比赛模型](competition.md#账号与报名)。

## 比赛与授权

Match 聚合有序 Assignment 环境：Offensive Match 属于一支红队，Adversarial Match 属于固定红蓝配对。固定席位只属于 Match，环境归属把每个 Assignment 连接到 Match。

红席获得攻击接入并提交当前 generation 的 flag。蓝席和 Offensive 观察者只能读取、查询和导出授权环境的观测。每次观测查询、导出、凭证认证和计分提交都重新检查当前 Match、Assignment、席位和 generation。

创建和重置会原子写入 generation、flag 实例和生命周期事件。重置先撤销旧接入并完成资源暂停，再提交新 generation；成功条件是新环境 ready。成绩跨 generation 保留，同一 objective 只奖励一次。

队伍登录 token 只用于换取可撤销浏览器 session。Agent token 绑定 Assignment、scope、generation、成员关系和有效窗口，原文只显示一次。浏览器写请求使用 HttpOnly session、Origin 和 CSRF 校验。

赛题版本不可变；比赛清单变更、退休和重导入通过持久事务与 journal 执行，不能重用旧运行身份或凭据。主线的全局目录删除仍拒绝任何比赛引用，不能把比赛内退休等同全局删除。具体规则见[赛题变更与历史](competition.md#赛题变更与历史)。

## 环境执行

Apply 和 Destroy 先写入持久 journal。Apply 固定 revision、输入摘要、幂等 key 和 deadline；未知受理时重用原 key 和 payload。只有运行完成且权威库存为空时才释放资源所有权。

控制器启动前检查 Sysbox 的 durable Apply、keyed Destroy 和 claim replay 能力。接受 `sysbox-runtime-v1`，兼容既有 `sysfield-runtime-v1`/`cyberfield-runtime-v1`；协议名称不会代替必需能力检查。同时要求 `cleanup_receipt_protocol=1` 和 `run_error_protocol=1`；必须先升级 Sysbox，再升级此消费者。必需能力与协议以 `services/match/api/sysbox-runtime-compat.v1.json` 为结构化、版本化清单，Go 准入契约测试与只读升级预检共同消费它，避免脚本、Go 常量与文档各自维护。

发布前的只读升级预检复用实例解析和既有 journal 诊断，不建立第二套 journal，只执行只读 SQL 与 GET。它分别记录当前端点实际能力和目标版本随发布提供的能力声明，不能用旧端点结果证明目标能力；报告绑定实例、目标声明和观测快照，目标证据缺失或不完整时为 `unknown`，只有全部必需检查通过才是 `compatible`。预检不替代启动准入，也不是长期升级许可。

新版部署将执行交给独立 host-supervisor；非 root agent 只持通信凭据、session 和公钥，不持数据库凭据、provider socket 或签名私钥。API、host-supervisor、agent 使用同一镜像。首次初始化见[部署指南](../deploy/README.md#新版-sysbox-首次初始化)。初始化检查只读，写入在同一实例锁内重新检查并原子发布，完成标记最后发布；注册 intent 与 enrollment 文件用于区分“尚未注册”和“可能已受理”，无法证明身份一致时阻断而不是重新注册。sysfield-match 控制器与 Sysbox API 各运行一个实例；worker 数量只改变并行度。

切换 Assignment 时，事务会更新活跃槽位、撤销旧 lease 并使旧接入包失效。数据面注销通过持久队列重试，确认前不复用地址。

## 观测归档

固定版本 Tetragon 是 `campaigns/observations` 的唯一 writer。观测源将事件写入有序 JSONL、manifest 和 segment；消费者只读取已提交前缀。Loki 游标和进程状态保存在 `observation-consumers/loki`。

观测查询是在线视图，规范导出独立于 Loki。导出冻结 manifest 前缀，续传绑定 segment 和字节偏移；完整 checkpoint 才确认 chunk，`complete=true` 才表示快照完成。每个查询和导出 chunk 都重新授权。

已归档比赛的完整取证包由管理员在 `assignment_cleanup=complete` 后提交后台任务生成。任务校验每个 generation 的规范观测，再封装原始 manifest、已提交 segment 和比赛数据库快照；ZIP manifest 记录条目摘要，整包另有 SHA-256。下载凭据只对应单个已完成任务，HTTP Range 支持续传。

蓝队只能访问其 Match 授权的观测租户；不同 Adversarial 配对使用不同租户。管理员 Grafana 视图可以按比赛和 Match 查看全部环境。Grafana 数据源授予整个 Match 租户，不能用默认 LogQL 过滤代替授权。Grafana 当前仅对平台管理员开放，所有非管理员（包括蓝队和既有 cookie）均拒绝；蓝队使用精确 Assignment 授权的观测工作区。管理员在 Grafana 内仍是 Viewer，通过 viewers_can_edit 开放 Explore；网关只允许读取及同源原生查询 POST，拒绝持久写操作。退休历史不因重导入而删除。

赛题移除后，选手不能再读取或导出其环境观测，已签发的观测凭据也会失效。退休记录及观测保留给管理员用于诊断、审计和归档；相同赛题重导入后使用新的 Assignment 与运行身份。

## 数据库迁移

迁移文件按编号追加并固定 SHA-256 校验和。当前 Match schema 以聚合 Match、Match 席位、环境归属和 Offensive 观察授权为核心；新实例从完整迁移链初始化。

## 场景可见性

场景 revision 必须显式声明 `contestant_view=full|entry-only` 与 `contestant_observation=assignment|admin-only`。发布用例在外部 I/O 前验证策略；运行时从可信 revision 读取并拒绝无效策略。网络可见性与观测资格独立，观测资格始终以当前 Match、Assignment 和 generation 为基础。`admin-only` 进一步收窄权限，覆盖观测 API、gateway 续传及 Grafana 租户访问。具体字段见[赛题编写指南](scenarios.md)。

## 账号注册与资格

浏览器会话记录认证方式；OIDC 验证 issuer、签名、audience、nonce/PKCE 及受信任身份。普通密码采用 Argon2id，注册邀请码只保存摘要，核销与审批原子提交。凭据不按姓名或邮箱自动合并，暂停账号不能被再次登录自动批准。

账号状态、注册/比赛码区分与报名事务见[比赛模型](competition.md#账号与报名)；API 字段和状态码以正式契约为准。

### 观测存储安全门槛

Tetragon 仍为唯一 canonical writer。专用归档盘由宿主挂载表、实际设备号、持久文件系统类型和卷标识联合确认；生产源在订阅前预检，后台周期复核。容量以不可变原子快照发布，队列过滤不读取挂载表或磁盘。采样过期、存储错误和 perf reader 未就绪均不能报告 source ready。原 manifest、事件 ID、消费者 cursor 和导出 checkpoint 语义保持不变；本地自动回收尚未启用。见[观测存储](observation-storage.md#观测磁盘安全门槛)。

### 资源回收证据

Destroy 的 `done` 只有携带匹配 Run 身份、排队时间、revision 和租约的 cleanup 回执才进入回收完成阶段。
后续检查必须提供空的 `unfinished_actions`，以及与当前 topology UID/state serial 一致的 `current_recorded` 清理回执。
缺失状态、未知回执、活动操作和未完成动作都会阻止元数据删除；消费者不请求 force 删除。
元数据删除仍由 Sysbox 在服务端重新核验归属与最新操作，空资源列表本身不是外部资源不存在的证明。
失败记录保留稳定错误分类，不保存原始 provider 错误到生命周期 journal；错误码不授权释放，也不触发新 key 的自动重试。

释放证据分两类：仍存在的拓扑必须由已确认的 destroy run、cleanup 回执和空库存证明；目录缺失必须来自受信任 Sysbox
的成功响应，匹配所请求的 topology，并明确报告 `gone`、无 workspace/state、在途 Run 和 placement。
普通查询的 nil、单独的 HTTP 404、字段缺失或身份矛盾不授权释放。缺失判据依赖实例配置正确和 Sysbox 持久状态完整，
不等于控制面独立扫描了宿主。终态提交遇到相反证据必须阻断。

释放意图先写入 `assignment_runtime_operations`，再观察或调用 provider；provider 不可达时意图保留并在后续轮次重试。
确认无需新 Destroy 仍须完成本次业务意图，尤其暂停要保留 reset 所要求的精确 generation/revision 记录。
空 `external_ref` 只表示本地未记录回执，不证明 provider 从未受理。已记录 Run 引用的失败操作保留错误分类并等待 operator recovery。
`archive_cleanup_absent` 表示本次结清依赖目录缺失，`archive_cleanup` 表示使用 provider 确认的释放；两者不推断环境是否从未创建。
