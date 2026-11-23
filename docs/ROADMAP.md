# 后续工作

仅记录尚未开工的能力，不承诺发布日期。开工后在 [ongoing](ongoing/README.md) 记录任务；完成后更新核心指南和 CHANGELOG，删除对应小节。当前能力以所在分支的指南、源码与 API 为准。

## 观测存储

已交付的磁盘门槛、封存、本地压缩、压缩读取和健康状态，统一在[观测存储指南](observation.md)维护。本页只记录尚未交付的能力，不定义新的现行保证。

| 后续工作 | 当前缺口 | 完成条件 |
| --- | --- | --- |
| 远端保全 | 仅有 `RemoteEvidenceStore` 接口及测试替身，无远端适配器 | 上传、完整内容验证、版本绑定读取和失败恢复通过真实存储验收 |
| 本地空间回收 | 不删除原始 JSONL、manifest 或 seal | 远端完整包可恢复，消费者依赖已满足，授权和逻辑 cursor 保持兼容 |
| 历史存储迁移 | 无自动迁移 CLI | 有归属核验、备份、校验、断点恢复和回滚，不修改活动实例证据 |
| 细粒度证据健康 | 现有管理员概况尚非完整覆盖分析 | 按 Match/Assignment/generation 展示缺口、真实损失及恢复证据 |
| 生产容量验收 | 单元/临时库测试不等同目标负载 | 在隔离宿主记录源吞吐、丢失、磁盘故障及恢复，验证拟定容量目标 |

所有后续实现必须保持 Tetragon 唯一 writer、已提交前缀与事件身份不变，不能将派生索引或远端元数据单独当作完整性证明。

## 传感器升级并启用 kprobe-multi

传感器从容器启动到开始记录事件约需 27 秒，这段时间里的事件不会被采到。固定的 Tetragon 是 v1.0.0，并以 `--disable-kprobe-multi` 运行。

实测（2026-11-18，本机内核 6.8.0-136，现行策略 36 个挂载点）：

- 时间按挂载点计，每个约 0.7 秒：每个挂载点单独加载一整套程序和 map。去掉全部 selector 或全部返回值探针，启动时间都不变（26.9 秒、26.7 秒）。
- 去掉 `--disable-kprobe-multi` 后 v1.0.0 无法启动：`bpf_multi_kprobe_v61.o` 在校验器走完之后被内核以 invalid argument 拒绝，map 全部加载成功。

另一个项目在同一内核版本上用 Tetragon v1.7.1 的经验（由其维护者提供，本仓库没有复现）：kprobe-multi 可以加载，启动从约 36 秒降到 9 至 10 秒；multi 模式下一个策略的前缀表外层 map 只有 8 个槽位，需要一个用户态补丁让内容相同的前缀表复用同一个槽位，否则在第 9 张表失败；该补丁按 v1.7.1 的函数体精确匹配，换版本需重做；同一个符号不能挂两次。

现行策略按这些约束核对的结果：前缀表写了 14 张、内容不同的 4 组，后缀表写了 11 张、内容不同的 2 组，没有重复的符号。去重之后装得下前缀表；后缀表的槽位上限未核实。

| 后续工作 | 当前缺口 | 完成条件 |
| --- | --- | --- |
| 归档集成重新适配 | 归档代码是编译进 Tetragon v1.0.0 的，依赖它的进程内订阅接口 | 在 v1.7.1 上重新集成，保持 Tetragon 唯一 writer、已提交前缀与事件身份不变 |
| 前缀表去重补丁 | 不去重时 multi 模式装不下现行策略 | 补丁随构建固定并校验目标版本；后缀表的上限核实后按需同样处理 |
| 执行宿主内核核对 | kprobe-multi 需要内核 5.18 以上并开启 `CONFIG_FPROBE`。本机满足；双 worker 实验环境自编的 6.1.190 guest 内核没有开启；线上宿主未核对 | 每类执行宿主都确认；不满足的宿主明确回落到单 kprobe 并接受原有启动时间，或更换内核 |
| 返回值探针 | 35 个挂载点带返回值探针，multi 模式下的限制未核实 | 采集到的字段与现在一致，或把差异写入观测指南 |
| 验收 | 无 | 现有观测套件全部通过；记录升级前后的启动时间 |

## Windows guest 观测

离线 ETW 不等于 canonical 归档或蓝队工作区已接入。完成条件是可信身份归属、授权读取、导出与丢失证据在隔离实机通过验证；依赖与当前限制见 [VM 指南](../deploy/optional/vm/README.md#windows-ad-and-offline-etw)。

## 真实浏览器与后端联测

现有浏览器预览不证明真实后端闭环。后续增加少量真实登录、建赛、队伍访问、授权观测与归档路径；依赖隔离栈和可核验的清理范围，不能把 mock 浏览器测试改名作为验收。

## API 端点继续收敛

契约已补成功响应、认证状态码和有界结构检查；以下尚未实施：

| 范围 | 当前调用证据 / 约束 | 完成条件 |
| --- | --- | --- |
| 四条旧榜单入口：管理端及 contestant 的 `/scoreboard`、`/scoreboard/history` | 前端 `features/dashboards/scoreboard.tsx` 已请求 snapshot；`tests/e2e/harness/scoreboard.py` 以及 single_host、multihost、external 套件仍调用旧管理接口 | 迁移到各自 `/scoreboard/snapshot`，只比较 standings/series 而非会变化的 snapshot_at；保留授权/隔离测试后删除旧路由、handler 和专用 DTO |
| 通用错误 code | 当前通用错误只有 error 文案；reset、发布策略等局部接口定义业务 code | 制定稳定分类与重试语义，逐步迁移消费者；不把 HTTP 状态字符串冒充业务错误码 |
| 大列表与运行查询 | Assignment 列表逐个同步观察运行状态；分页方式不统一 | 独立设计分页和有采样时间的运行投影，保留不可达/未知与不存在的区别 |
| 完整 OpenAPI 校验与响应验证 | 当前测试覆盖有限关键结构和 wire 字段，不是完整规范验证器 | 接入可维护的规范校验器与关键 handler 响应验证，明确依赖和 CI 入口 |

保留独立用途的接口：`/contestant/scores`、`/contestant/sla` 有页面调用；`/access` 有接入撤销和边界测试；`/verify-flag` 提供管理员归属校验；`/analysis/environments`、`/b-score/targets`、`/scoring-adjustments` 属于外部分析协议；观测引用写入与导出下载有服务/脚本消费者。不能因浏览器无调用而删除。

## 业务日志链路（业务扣分的输入）

业务扣分（扫描、POC、蜜罐）需要规范化的业务事件作为输入，目前没有进程生产它们，业务链路在生产里没有输入；E2E 只覆盖行为类告警，所以生产里业务三类扣分没有启用，扣分上限是 25%。阶段 1 已完成，阶段 2、3 尚未开工。已查实的现状：

- 仓库里有三套采集或导出，布局互不相同，没有一套产出检测服务读的 `<根>/<比赛>/<Assignment>/<代>/*.jsonl`：
  L3 常驻采集器 `scripts/export_l3_app_logs.py`（在 Docker 宿主机上跑，直连平台数据库，场景名写死为
  `L3-manufacturing-prod-v2`，当前仓库里没有这个场景），解析器假定的外部 L5 常驻采集器（代码不在本仓库），
  以及 `export_l3_forensics`、`export_l5_forensics` 两个一次性取证导出。
- 解析器里写死的场景名已过期：`SCENARIOS` 里是 `L5-port-customs`，现在叫 `L5-port-customs-backup`；
  列了 `honeypot-core`，`L5-manufacturing-prod` 的 HCL 节点资源里没找到它。
- 采集器假设单机，生产是控制节点加 `worker-01`、`worker-02`，容器在 worker 上。
- 平台只读 `contestant_view`、`contestant_entry_nodes`、`contestant_observation` 几个元数据键，其他键不校验，
  所以赛题可以新增声明键而不改 Go，校验放在 `scripts/scenario_preflight.py`。

设计原则：规则层纯函数只认规范化事件；赛题声明要采什么，而不是代码写死；采集发生在容器所在的 worker；
每个 (Assignment, 代次) 一份只追加、带稳定 `event_id` 的规范化记录；检测服务始终只是消费者。

| 阶段 | 内容 | 状态 |
| --- | --- | --- |
| 1 | 原生格式解析从 `core/rules` 移到 `adapter/collector`，清死导入，加分层守卫，不改行为 | 已完成 |
| 2 | 赛题声明键 `business_logs`（节点、路径、解析器），`scenario_preflight` 校验；解析器不再读写死的场景表；提供把一个采集目录转成规范化 JSONL 的命令行转换器 | 待排期，先决定首批场景，以及外部 L5 采集器是否仍在运行、由谁维护 |
| 3 | worker 上的采集器及其到检测服务的传输 | 需要单独的设计文档 |

阶段 3 的传输有两个方向：复用 gateway 按 Assignment 和代次逐页重新授权的导出通道（符合"每个导出块都要重新
授权"，业务日志含攻击流量，授权不能放松，但要改 Go 的 worker reader、gateway 和 OpenAPI），或由 worker
主动推送到检测服务（改动小，但要新增一套认证并绕开现有授权模型）。倾向前者，阶段 3 开始前再定。
L3 常驻采集器（单机、直连数据库、场景名已失效）是否在方案 B 中退役，也待定。

## worker 放置与准入的度量不一致

放置按个数、准入按资源，是度量不一致。可选方向：按赛题占用加权放置；或允许在“Sysbox 尚未接受任何 Run”之前，因准入拒绝而
有限次重选 worker（现有的不变式是放置只写一次，需要先论证这样不会破坏释放证明和 Run 的归属）。目前尚未决定。

背景、证据和运维建议见 [worker 容量与放置](guide/worker-capacity.md)。

## 质量与架构改进

复核后的分批方案；四批都尚未开工，每批独立 PR：

| 批次 | 范围 | 验收 |
| --- | --- | --- |
| 质量门禁与文档卫生 | Go 并发路径 `go test -race`；可持续维护的静态检查；关键 OpenAPI/Go/TS wire DTO 契约断言；已跟踪文件脱敏 | 聚焦测试、静态检查、契约测试、文档链接通过；未覆盖范围在 PR 说明 |
| reset 策略边界 | 把配额、冷却、角色和审批的纯策略移入 core/app 可单测函数；adapter 仍在事务内读取已授权状态并按原锁/CAS 写入 | 纯策略单测；PostgreSQL 并发、幂等、配额、冷却、审批和身份复核测试保持有效 |
| 前端资源请求协调 | 先规范 auth/session 身份代次与 campaign/assignment 作用域，再做 in-flight 去重；只对适合的只读资源加短 TTL 缓存 | 登录/登出、身份切换、campaign/assignment 切换后旧响应不覆盖新数据；错误、刷新和轮询有回归 |
| adapter 与 gateway 边界 | gateway 业务 handler 迁入 adapter；用窄接口解开 dashboards 对 PostgreSQL 具体类型的依赖；补依赖白名单测试 | 路由、错误、认证/授权、观测导出续传测试通过；OpenAPI 双向 parity 通过 |

完成条件：四批分别合入，核心指南和 [CHANGELOG](CHANGELOG.md) 同步；没有把未合并内容描述为当前能力。
