---
title: 路线图与进行中
description: 尚未开工的缺口、已开工任务的状态与完成条件。
---

# 路线图

## 进行中

只收录已开工、尚未验收完成的任务。已完成的任务不留在本页：行为变化写入[变更记录](changelog.md)，实现取舍留在 Git 和 PR。本页只记录范围、当前状态、剩余项和完成条件，不写每日流水。

| 任务 | 状态 | 剩余项 | 完成条件 |
| --- | --- | --- | --- |
| [CI 接入与验证分层](../../tests/ci/adoption-plan.md) | 仓库目前没有可用的 CI runner；普通 runner 连接及本地 smoke 曾在 2026-11-20 验证；CI 文档已建立 | 服务器派发验收、普通 job 迁移、选择规则、E2E 资源与汇总门禁 | 实际提交的完整证据，失败和缺失结果阻止合并；真实套件独占执行 |
| [持久集群 lab](lab/persistent-cluster-lab.md) | 阶段 0 验证完成（控制面可在 4 GiB guest 稳定运行，回环入口与审计可用）；阶段 1 起实施 | `tests/e2e/lab` 包、持久 guest 生命周期、控制面按文档部署、远程栈、剧本、截图、归档与销毁命令 | 在真实宿主机上跑通全流程并保留集群，一条命令可归档销毁，报告写入实测数字 |
| 观测静默丢失（worker 数据目录与观测盘挂载点不一致） | 2026-11-25 真实 lab 发现：数据目录用默认 `/var/lib/sysfield-worker` 而观测盘挂在 `/var/lib/sysfield/campaigns` 时，Tetragon 不写归档且无报错，控制面观测健康只反映本机 | worker 侧门禁失败要报错并暴露到健康；部署步骤固定数据目录或挂载点；补回归 | 用错配的数据目录启动 worker 会明确报错，正确配置下归档可见 |
| [管理端节点视图](designs/worker-node-view.md) | 设计草案已写，未实现 | 只读节点接口、「节点」页、观测卡片按 worker 显示、控制面抓取 worker 资源指标 | 管理端能看到每台 worker 的状态、容量、负载与观测健康；失联 worker 只影响自己那一行 |
| 运行架构收尾 | 事故链修复、独立 Sysbox、失败重试、状态展示与端到端套件已合入两边 `dev` | 升级演练；多 worker 诊断脚本；未使用的计算；数据库集成测试连续运行；真实 provider 的残留清理验收 | 用目标旧镜像走完升级/回退演练，并把结果写入部署与运维指南 |
| 1120 联测的检测与评分收尾 | 检测服务与评分服务已在生产运行，评分服务处于发布模式，B 榜按累计口径发布扣分 | 比赛关闭后的整场归档封存与历史告警可读核验；生产负载与故障矩阵验收 | 完成归档封存核验；记录负载参数、观察窗口、失败注入与恢复结果 |
| 动态 worker | 表与刷新、增加 worker（含回填）、退役、`worker up`、`worker bundle`/`preflight`、观测与 SLA 探测默认开已合入 `dev`；真实栈：完整版 `make e2e-multihost-elastic` 与快速版 `make e2e-multihost-failover` 于 2026-11-25 各通过一次（见[完整版报告](../../tests/e2e/reports/elastic-full.md)、[快速版报告](../../tests/e2e/reports/elastic-fast.md)）；两者共用 `tests/e2e/support/dynamic_flows.py` 与同一个 `ElasticStack` 底座，区别只是解题方式 | 把 `e2e-multihost`、`e2e-multihost-failures`、`e2e-worker-admission` 也迁到 `ElasticStack` 底座；旧 `e2e-multihost-detection`/`e2e-multihost-deploy` 套件退役（两条新测试已覆盖其内容，尚未删除）；**“检测发布”阶段原因未明的间歇失败**（约 12 次出现 4 次，之后多次未复现）未解释、未修复 | 旧套件由 `ElasticStack` 取代并删除；间歇失败有根因或有可靠的复现证据 |
| 重置时指定目标 worker 与放弃残留 | 放置提示（`require`/`avoid`）与残留确认已合入 `dev`（迁移 041、043）；放置提示与队内重置由完整版覆盖，worker 失联、残留确认、恢复后自行解决由快速版覆盖（2026-11-25 通过） | 前端与命令行入口未做（目前只能用接口） | 前端与命令行有入口 |
| SLA 的多机适配 | worker 侧 Blackbox（每台 worker 默认运行，不属于 `observe` profile）、`/v1/sla-targets`、按 worker 探测与失联告警已合入 `dev`；两条 E2E 都覆盖探测覆盖与失联（缺数据而不是 0，告警规则 `for: 3m`） | 进程存活探测（`process_alive`）有意未做，仍是 TODO | 决定是否引入进程探测并有使用方 |
| 管理端与选手端环境列表在 worker 失联时整体 500 | 现状：`GET /v1/campaigns/{id}/assignments`、按队伍列表和选手端 `GET /v1/contestant/me` 都经 `observeAssignment`，**任一拓扑所在 worker 不可达就整体返回 500**（代码注释的取舍是不编造 `gone`）；快速版审计只在失联窗口内容忍总览接口的 500 | 新增诚实的 `unreachable` 阶段：列表继续返回其余环境，不可达的标 `unreachable`，另加 `unreachable_count`；OpenAPI 的 `phase` 枚举与前端 `Phase`、`PHASE` 显示表同步；判据只认网络层不可达，其他错误仍 500；旧前端遇到未知阶段的行为要先确认（枚举变化需前后端一起发） | 失联窗口内三个接口返回 200 且该环境为 `unreachable`；快速版把“容忍 500”改为断言；契约与前端测试通过 |

## 运行架构收尾

目标形态与职责边界以 [架构](../concepts/architecture.md)、[边界](../concepts/boundaries.md)、[多宿主运行](../concepts/workers-and-placement.md)为准；本页只记剩余工作，不重复设计。

当前验证基线：

- 验收镜像为较早的 Sysbox 构建（`62295506`），弹性 E2E 使用 `f027fb03`；`e2e-multihost` 3 passed、`e2e-multihost-failures` 1 passed、`e2e-failure-recovery` 3 passed。Sysbox dev 已合入 #130（节点自行退出后附件消失的刷新归为 NotFound，真实特权用例通过，见[事故记录](incidents/2026-11-24-node-exit-blocks-destroy.md)），生产 worker 仍是 `ca51dd56`，**尚未换镜像**。
- 单机事故重现、失败 Apply/Destroy 收尾、独立 Sysbox、失败清理重试、运行位置与诊断展示都已合入。
- 真实对象上只覆盖了 Docker 赛题；Firecracker、libvirt 与隔离网络对象的失败清理仍以单元测试为主。

剩余项：

1. **升级演练**：用线上实例实际的旧镜像走一遍 `make release-rehearsal`，记录升级、回退和未结动作的处理结果。
2. **多 worker 诊断脚本**：`scripts/runtime_recovery.py` 仍只接受一个 Sysbox 地址（`--sysbox-url` 必填）；改为按 worker 清单工作，或由运行视图取代后删除。
3. **未使用的计算**：`reconcile/loop.go` 算出孤儿拓扑但没有使用方（2026-11-23 复核：仍只有赋值，没有读取）；确认后删除或接入诊断。
4. **数据库集成测试连续运行**：同一个库上连续跑两次会因上一轮遗留的接入租约失败；这是早于本计划的问题，需要单独修。2026-11-23 复核：在同一个临时库上连续运行 `go test ./internal/adapter/postgres`，第一次通过，第二次仍失败。
5. **真实 provider 的残留清理**：libvirt 删除后按策略保留的目录/磁盘、没有 `.managed` 记录的目录，以及隔离网络在“netns 已建、身份未写回”之间崩溃的人工处置，仍缺统一命令/手册。

完成条件：升级演练有可复核记录；诊断脚本或运行视图覆盖多 worker；真实 provider 的受限场景至少各有一条证据，其余明确列为未覆盖。

## 1120 联测的检测与评分收尾

检测与评分的行为、部署和限制见[检测指南](../concepts/detection.md)、[蓝队扣分契约](../reference/blue-team-penalty-contract.md)和[检测 Docker 部署](../../deploy/detector/README.md)；本节只记剩余工作。

剩余项：

### 1. 整场归档封存

比赛关闭后，核验检测服务的数据源逐代进入 `sealed`、历史观测和告警在归档之后仍可读、worker 资源已释放；把结果记入检测指南。

完成条件：1120 联测归档后上述三项都有可复核记录；有缺口的明确写出。

### 2. 生产负载与故障矩阵验收

范围：B 榜启用目标数、轮转周期、目标输入规模、单次查询耗时；检测与评分服务的状态卷恢复和限流重试。验收记录必须包含负载参数、观察窗口、失败注入和恢复结果，不能用本地单元测试替代。

完成条件：至少一场多队、多题、含重置和归档的真实运行通过；记录吞吐、错误和恢复边界；未覆盖的规模明确写出。

## 尚未开工

仅记录尚未开工的能力，不承诺发布日期。开工后移到上面的“进行中”；完成后更新核心指南和变更记录，删除对应小节。当前能力以所在分支的指南、源码与 API 为准。

## 观测存储

已交付的磁盘门槛、封存、本地压缩、压缩读取和健康状态，统一在[观测存储](../concepts/observation.md)维护。本页只记录尚未交付的能力，不定义新的现行保证。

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

离线 ETW 不等于 canonical 归档或蓝队工作区已接入。完成条件是可信身份归属、授权读取、导出与丢失证据在隔离实机通过验证；依赖与当前限制见 [VM 指南](../../deploy/optional/vm/README.md#windows-ad-and-offline-etw)。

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

## 质量与架构改进

复核后的分批方案；四批都尚未开工，每批独立 PR：

| 批次 | 范围 | 验收 |
| --- | --- | --- |
| 质量门禁与文档卫生 | Go 并发路径 `go test -race`；可持续维护的静态检查；关键 OpenAPI/Go/TS wire DTO 契约断言；已跟踪文件脱敏 | 聚焦测试、静态检查、契约测试、文档链接通过；未覆盖范围在 PR 说明 |
| reset 策略边界 | 把配额、冷却、角色和审批的纯策略移入 core/app 可单测函数；adapter 仍在事务内读取已授权状态并按原锁/CAS 写入 | 纯策略单测；PostgreSQL 并发、幂等、配额、冷却、审批和身份复核测试保持有效 |
| 前端资源请求协调 | 先规范 auth/session 身份代次与 campaign/assignment 作用域，再做 in-flight 去重；只对适合的只读资源加短 TTL 缓存 | 登录/登出、身份切换、campaign/assignment 切换后旧响应不覆盖新数据；错误、刷新和轮询有回归 |
| adapter 与 gateway 边界 | gateway 业务 handler 迁入 adapter；用窄接口解开 dashboards 对 PostgreSQL 具体类型的依赖；补依赖白名单测试 | 路由、错误、认证/授权、观测导出续传测试通过；OpenAPI 双向 parity 通过 |

完成条件：四批分别合入，核心指南和 [变更记录](changelog.md) 同步；没有把未合并内容描述为当前能力。
