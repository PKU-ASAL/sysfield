# 架构设计

CyberField 是单实例比赛控制面。它保存 Campaign、队伍、不可变赛题 revision、定稿 Match/Seat、Assignment、接入、计分、重置和观测授权。Sysbox 收敛拓扑，WireGuard 隔离接入，固定版本 Tetragon 写观测归档，Prometheus/Loki 提供指标与日志。正式 HTTP 与 Sysbox 协议分别见 [CyberField OpenAPI](../api/cyberfield.v1.yaml) 和 [Sysbox 契约](../api/sysbox.v1.yaml)；操作步骤见[运维指南](operations.md)。

## 代码与数据边界

- `internal/core` 作纯业务决策；`internal/app` 编排用例并定义窄端口；`internal/adapter` 实现 HTTP、PostgreSQL 与外部协议；`cmd` 只装配依赖。应用层不导入 adapter，HTTP 不消费 PostgreSQL 行类型。
- PostgreSQL 是比赛身份、状态、奖分和持久资源操作的事实来源。生命周期状态、事件和资源簿记按真实不变式放在同一事务；CAS 失败不追加事件。外部 I/O 的诊断事件不宣称跨系统 exactly-once。
- `web/src/app` 只管路由、认证门禁和布局；`web/src/features` 持有业务页面与请求。前端按身份隔离异步响应，显式区分加载、空值和读取失败。页面可见性不代替后端权限判断。
- 已发布数据库迁移只追加，不能修改旧 SQL 或校验和。CyberField 控制器与 Sysbox API 均为单实例；worker 数量只影响并行度，不改变执行协议。

## 比赛与席位

Campaign 依次经历 `draft → committed → open → closed → archived`。`committed` 冻结比赛配置，但可登记队伍和对局的环境记录；运行资源只在 `open` 后激活。Offensive 前 `max_active_per_team` 道环境等待红队首次登录，adversarial 固定配对的首个环境在开赛后收敛；后续按环境切换，只有席位已满才暂停旧环境。归档保留比赛、成绩、事件和观测；只有 `assignment_cleanup=complete` 才证明资源已释放。[比赛模型](competition.md)描述 Match、代次和 YAML。

管理员看到的 Match 是多环境聚合：Offensive 由一支红队拥有，Adversarial 由固定红蓝配对拥有。每个 Assignment 仍有不可变的每环境席位记录，供计分、reset 和历史外键使用。红席获得攻击接入、提交当前 generation flag；Offensive 的 Match 观察者和 Adversarial 蓝席只能读取当前及已授权历史 generation 的观测并导出归档。蓝队不能提交 flag、直接修改资源或取得攻击包；红席不能读蓝队观测。Offensive 仅红席可自助申请 reset；adversarial 参与席位的申请须管理员审批。防守写操作和 writeup 计分不是当前能力。

观测授权从当前聚合 Match 与其 Assignment 关联解析；计分、reset 和资源协调仍核对该环境不可变席位，不能从 `assignment.team_id` 或拓扑名称推断。Offensive 建队事务保存所有赛题的 Assignment、定稿红席和 digest-only flag 实例，环境初始非活跃；adversarial 创建配对事务一次保存所选题目及固定红蓝席位。额度在 campaign 行锁内检查，已定稿的每环境席位不能改派或补入。Award 绑定每环境记录、Assignment、Campaign、红席和收分队伍；调用者不能选择收分方。

flag 由 assignment、generation、objective key 唯一派生。创建、reset 和自动重建将新代次、实例与事件原子提交。只接受当前代 flag，同一 objective 跨代只奖励一次。reset 是持久请求，独立受理、审批与执行；开始后先 fence 旧接入、确认暂停和 peer 注销，再原子切代，直到新环境 ready 才成功。旧成绩与历史观测保留。

## 认证与接入

UAAA OIDC 证明外部身份，本地模式验证已持久化的管理员密码哈希。CyberField 自己保存稳定用户 UUID、角色、比赛成员与 Seat。学号、邮箱和前端路由不授予权限。所有 `/v1` 请求先鉴权；浏览器使用 HttpOnly session，写请求检查精确 Origin 和 CSRF。无效的显式 Bearer 不回退到 cookie。

队伍登录 token `cf_team_` 换取可撤销 session，不是 API Bearer；Offensive 红队首次登录同时激活配置上限内的最前面赛题环境。Agent opaque token `cf_` 原文只显示一次，按 assignment、scope、generation、成员关系、窗口和撤销状态限制。轮换队伍 token 不自动踢出旧 session，需显式撤销。观测网关与 API 使用同一身份边界，每次查询和导出 chunk 重新授权；内部采样器使用部署专属身份卷，不借用管理员凭据。

切换 active Assignment 在一次事务内更新所有参与者的活跃槽位、标记旧 lease 撤销和使旧包失效。数据面注销由持久队列重试；确认前不回收隧道地址。暂停意图跨取消和重启保留，旧资源未清完前不能重建。重复激活不延长就绪期限，切回 ready 环境保留 generation 与 subnet；failed 环境需要显式 reset。provision 显式准备加密接入包，GET 只读取有效包。

## Sysbox 资源执行

所有 Apply/Destroy 先持久化操作。Apply 的 revision、输入摘要、key 和 deadline 在提交前固定，明文输入由可信 assignment、主密钥与原代 subnet 重派生。受理未知时复用原 key 和 payload；已确认失败的 Apply 在更新的业务意图原子移交前仍保有资源所有权。只有 run 完成及权威空库存允许清理元数据，单独 404 不是释放证据。

启动在连接数据库前核验 Sysbox 的 durable Apply、keyed Destroy 与 claim replay；API 和 agent 使用同一经过验收的镜像。claim replay 只向原 agent/claim 返回尚有效的原租约，不延长它。故障恢复保留 journal 与原 operation 身份，不切换旧执行器，也不删除迁移行。[运维指南](operations.md#资源执行与诊断)给出发布和只读诊断步骤。

## 观测归档

固定版本 Tetragon 是 `campaigns/observations` 的唯一 writer；不另建 WAL 或实时 sidecar 捕获。源端用有界异步 Docker 身份快照在队列前排除已确认无关容器；未知、共享 namespace、host PID 与瞬时查询失败保留最终归属判断。短 Docker ID 必须结合完整 ID 与 init namespace 核验；使用 `process.ns.pid.inum`，不在队列路径做 Docker/`/proc` I/O。未分类 host 负载不得落盘。

单 writer 同步有序 JSONL、目录和 manifest 水位后，消费者才读取已提交前缀。`cyberfield-obs` 与 process-exporter 只读归档：Loki 游标位于 `observation-consumers/loki`，进程集合和游标共用持久快照。消费者停机可补读已提交归档；sensor 停机、内核/队列溢出和提交前失败仍可能丢事件。源健康要求真实 perf reader 就绪，不由消费者在线推断。

Loki 查询是在线视图；规范归档导出独立于 Loki。导出首次冻结 manifest 前缀，续传绑定 segment 与字节偏移；完整 checkpoint 才确认 chunk，`complete=true` 才确认快照结束。断流、缺失或截断证据是错误，不是空结果。备份同时包含两个数据库、Sysbox home、campaigns 归档与 ownership、消费者状态和服务身份。[运维指南](operations.md#观测查询与导出)记录查询、导出和恢复操作。
