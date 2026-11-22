# 正在进行

只收录已开工、尚未验收完成的任务。已完成的任务不留在本页：行为变化写入 [CHANGELOG](../CHANGELOG.md)，实现取舍留在 Git 和 PR。本页只记录范围、当前状态、剩余项和完成条件，不写每日流水。

| 任务 | 状态 | 剩余项 | 完成条件 |
| --- | --- | --- | --- |
| [CI 接入与验证分层](ci-verification.md) | 普通 runner 连接及本地 smoke 已验证；CI 文档已建立 | 服务器派发验收、普通 job 迁移、选择规则、E2E 资源与汇总门禁 | 实际提交的完整证据，失败和缺失结果阻止合并；真实套件独占执行 |
| 运行架构收尾 | 事故链修复、独立 Sysbox、失败重试、状态展示与端到端套件已合入两边 `dev` | 升级演练；多 worker 诊断脚本；真实 provider 的残留清理验收 | 用目标旧镜像走完升级/回退演练，并把结果写入部署与运维指南 |
| 平台功能与质量收尾 | A/B 双榜、身份与凭据已合入；蓝队扣分由独立检测服务和评分器完成，真实 dsh 验收已通过 | 生产负载验收；质量与架构改进的四批工作 | 完成生产吞吐/故障矩阵验收，四批改进分别合入并更新指南 |
| [worker 容量与放置](worker-capacity.md) | 风险和证据已记录，E2E harness 已加固，生产配置待运维处理 | 生产 `capacity`、阻塞告警、真实栈回归、放置与准入度量不一致的代码方向 | 生产配置并告警；有回归；代码方向有结论 |

## 运行架构收尾

目标形态与职责边界以 [架构](../architecture.md)、[边界](../boundaries.md)、[多宿主运行](../distributed-runtime.md)为准；本页只记剩余工作，不重复设计。

当前验证基线：

- 验收镜像为 Sysbox `62295506`；`e2e-multihost` 3 passed、`e2e-multihost-failures` 1 passed、`e2e-failure-recovery` 3 passed。
- 单机事故重现、失败 Apply/Destroy 收尾、独立 Sysbox、失败清理重试、运行位置与诊断展示都已合入。
- 真实对象上只覆盖了 Docker 赛题；Firecracker、libvirt 与隔离网络对象的失败清理仍以单元测试为主。

剩余项：

1. **升级演练**：用线上实例实际的旧镜像走一遍 `make release-rehearsal`，记录升级、回退和未结动作的处理结果。
2. **多 worker 诊断脚本**：`scripts/runtime_recovery.py` 仍只接受一个 Sysbox 地址；改为按 worker 清单工作，或由运行视图取代后删除。
3. **未使用的计算**：`reconcile/loop.go` 算出孤儿拓扑但没有使用方；确认后删除或接入诊断。
4. **数据库集成测试连续运行**：同一个库上连续跑两次会因上一轮遗留的接入租约失败；这是早于本计划的问题，需要单独修。
5. **真实 provider 的残留清理**：libvirt 删除后按策略保留的目录/磁盘、没有 `.managed` 记录的目录，以及隔离网络在“netns 已建、身份未写回”之间崩溃的人工处置，仍缺统一命令/手册。

完成条件：升级演练有可复核记录；诊断脚本或运行视图覆盖多 worker；真实 provider 的受限场景至少各有一条证据，其余明确列为未覆盖。

## 平台功能与质量收尾

- [独立检测与多宿主完整验收](detection.md)已实现并通过真实 dsh 验收，生产发布与整场归档封存仍在进行。

已完成、不再作为进行中任务跟踪：

- A/B 双榜、B 榜指令与后台投影、服务凭据与身份归并的后端/前端实现已合入 `dev`。
- 蓝队扣分链路是独立检测服务（`services/detection`）加评分器（`scripts/blue_team/detection_bscore.py`），旧的账本链路和 `deploy/blue-team` 已下线，不再兼容；见[独立检测任务](detection.md)。
- `make e2e-multihost-detection` 在真实多宿主栈上通过：三队真实 dsh、切题、重置、告警、B 榜扣分与归档，见 [E2E 地图](../../tests/e2e/README.md)。

剩余项：

### 1. 生产负载与故障矩阵验收

范围：B 榜启用目标数、轮转周期、目标输入规模、单次查询耗时；蓝队每队 worker/ledger/publisher 的独立部署、状态卷恢复和限流重试。验收记录必须包含负载参数、观察窗口、失败注入和恢复结果，不能用本地单元测试替代。

完成条件：至少一场多队、多题、含重置和归档的真实运行通过；记录吞吐、错误和恢复边界；未覆盖的规模明确写出。

### 2. 质量与架构改进

复核与分批方案如下，每批独立 PR，合入前不改变 `dev`：

| 批次 | 范围 | 验收 |
| --- | --- | --- |
| 质量门禁与文档卫生 | Go 并发路径 `go test -race`；可持续维护的静态检查；关键 OpenAPI/Go/TS wire DTO 契约断言；已跟踪文件脱敏 | 聚焦测试、静态检查、契约测试、文档链接通过；未覆盖范围在 PR 说明 |
| reset 策略边界 | 把配额、冷却、角色和审批的纯策略移入 core/app 可单测函数；adapter 仍在事务内读取已授权状态并按原锁/CAS 写入 | 纯策略单测；PostgreSQL 并发、幂等、配额、冷却、审批和身份复核测试保持有效 |
| 前端资源请求协调 | 先规范 auth/session 身份代次与 campaign/assignment 作用域，再做 in-flight 去重；只对适合的只读资源加短 TTL 缓存 | 登录/登出、身份切换、campaign/assignment 切换后旧响应不覆盖新数据；错误、刷新和轮询有回归 |
| adapter 与 gateway 边界 | gateway 业务 handler 迁入 adapter；用窄接口解开 dashboards 对 PostgreSQL 具体类型的依赖；补依赖白名单测试 | 路由、错误、认证/授权、观测导出续传测试通过；OpenAPI 双向 parity 通过 |

完成条件：四批分别合入，核心指南和 [CHANGELOG](../CHANGELOG.md) 同步；没有把未合并内容描述为当前能力。

## 维护规则

任务开工前记入 [ROADMAP](../ROADMAP.md)；任务完成或取消后删除对应小节，并在 [CHANGELOG](../CHANGELOG.md) 记录行为变化。本页保持 1 个文件；需要拆分任务时先确认它确实已开工且仍未验收。
