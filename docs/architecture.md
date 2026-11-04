# 架构设计

sysfield 由静态主站、公开 benchmark 与比赛平台 sysfield-match 组成。sysfield-match（兼容名称 CyberField）是单实例比赛控制面。PostgreSQL 保存比赛身份、生命周期、Match、Assignment、席位、接入、计分、重置和观测授权；Sysbox 收敛环境，WireGuard 管理接入，Tetragon 写观测归档，Loki 和 Grafana 提供查询视图。

[Sysbox → CyberField 交互架构工作台](sysbox-cyberfield/index.html)按六个章节介绍各层原理，可直接用浏览器打开；页面注明源码基线与 Sysbox 部署版本边界。

正式协议见 [CyberField OpenAPI](../services/match/api/cyberfield.v1.yaml) 和 [Sysbox 契约](../services/match/api/sysbox.v1.yaml)。

## 模块边界

- `apps/website`：Astro 静态内容、中英文赛事页和首页交互演示，不依赖会话。
- `apps/benchmark`：评测组件的独立开发预览，不提供生产站点外壳。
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

website 托管公开页面及 `/benchmark/`、`/en/benchmark/`，评测交互由 `packages/benchmark/view` 提供。match 仍独立挂载于 `/match/`。benchmark 组件不拥有导航、主题存储或路由；主站以 Astro React island 嵌入组件并传入语言，组件继承主站主题变量。主站赛事公告与比赛工作区有明确边界；公开演示不表示实时 Agent 状态。目录、主题、内容维护与跨应用测试见[前端指南](frontend.md)。

兼容 CLI、`CYBERFIELD_*` 环境变量、后端模块路径、数据库及持久目录不随品牌更名自动变化。迁移必须按实例身份与恢复约束执行。

PostgreSQL 是比赛状态和持久资源操作的事实来源。生命周期状态、事件和资源簿记在同一事务中提交；CAS 失败不追加事件。

[用户注册与比赛参与路线图](roadmap/participation-model.md)说明两种账号来源与统一比赛码报名的目标。当前 OIDC 用户状态与角色分离；已批准用户在一个 offensive Campaign 中只对应一条内部队伍，报名事务在 Campaign 容量锁下核验首次加入的比赛码摘要，再复用 Match 聚合并写入初始生命周期事件。已存在的用户报名在资格校验后幂等返回，不受比赛码轮换影响。

## 比赛与授权

Match 聚合有序 Assignment 环境：Offensive Match 属于一支红队，Adversarial Match 属于固定红蓝配对。固定席位只属于 Match，环境归属把每个 Assignment 连接到 Match。

红席获得攻击接入并提交当前 generation 的 flag。蓝席和 Offensive 观察者只能读取、查询和导出授权环境的观测。每次观测查询、导出、凭证认证和计分提交都重新检查当前 Match、Assignment、席位和 generation。

创建和重置会原子写入 generation、flag 实例和生命周期事件。重置先撤销旧接入并完成资源暂停，再提交新 generation；成功条件是新环境 ready。成绩跨 generation 保留，同一 objective 只奖励一次。

队伍登录 token 只用于换取可撤销浏览器 session。Agent token 绑定 Assignment、scope、generation、成员关系和有效窗口，原文只显示一次。浏览器写请求使用 HttpOnly session、Origin 和 CSRF 校验。

平台独立的“赛题列表”管理全局不可变 revision。committed 和 open 比赛可导入赛题并向指定 Match 追加环境。Offensive 导入时可分配到现有 Match；Adversarial 导入与分配分开，在对局页为固定配对添加比赛中已有的赛题。追加环境复用同一赛题变更用例，先保持休眠，固定席位和历史归属保持不变。移除前在比赛锁内确认所有关联环境均未活跃、重置或暂停中，然后保留历史关联并退休环境。后台 journal 完成清理，只有 assignment_cleanup=complete 才允许相同版本重导入。进度 lineage 连接恢复实例，fresh 实例使用新 lineage；计分对 lineage/objective 去重，保留或排除成绩通过显式可见性控制。变更、版本与幂等结果、flags 和事件在同一事务提交。陈旧请求及使用中移除返回 409。

## 环境执行

Apply 和 Destroy 先写入持久 journal。Apply 固定 revision、输入摘要、幂等 key 和 deadline；未知受理时重用原 key 和 payload。只有运行完成且权威库存为空时才释放资源所有权。

控制器启动前检查 Sysbox 的 durable Apply、keyed Destroy 和 claim replay 能力。CyberField 控制器与 Sysbox API 各运行一个实例；worker 数量只改变并行度。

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

OIDC 信任边界为部署配置的 issuer、签名验证、audience、nonce/PKCE 及已验证 subject/student ID；只有通过现有认证适配器的新账号直接批准，后续登录不覆盖管理员暂停决定。普通密码账号使用 Argon2id；未提交平台注册邀请码时 pending，管理员签发的单次 24 小时邀请码在同一事务中核销并批准账号。邀请摘要、签发人、核销人及注册审计持久保存，不保存邀请码原文，也不与 Campaign 比赛码混用。用户名和 bootstrap 管理员共用唯一命名空间；不按姓名或邮箱合并 OIDC 身份。

浏览器会话记录认证方式：`oidc`、bootstrap `local`、普通账号 `password`。普通密码账号在两种部署模式均可使用，bootstrap 本地会话不获得 OIDC 模式入口。普通账号和 bootstrap 的密码修改核验当前密码并撤销全部浏览器会话；OIDC 会话不能调用本地改密。所有账号报名共享比赛码、当前 approved 状态、容量锁与幂等事务。

### 观测存储安全门槛

Tetragon 仍为唯一 canonical writer。专用归档盘由宿主挂载表、实际设备号、持久文件系统类型和卷标识联合确认；生产源在订阅前预检，后台周期复核。容量以不可变原子快照发布，队列过滤不读取挂载表或磁盘。采样过期、存储错误和 perf reader 未就绪均不能报告 source ready。原 manifest、事件 ID、消费者 cursor 和导出 checkpoint 语义保持不变；本地自动回收尚未启用。见[运维指南](operations.md#观测磁盘安全门槛)。
