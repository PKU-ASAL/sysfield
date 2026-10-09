# CyberField 文档

当前实现只以以下文档为准：

- [架构](architecture.md)：模块、认证、比赛生命周期、环境收敛和资源清理。
- [运行指南](operations.md)：配置、测试、部署、赛题导入和故障处理。
- [部署与实例边界](../deploy/README.md)：共用 Compose、实例路径和清理语义。
- [状态迁移与恢复](operations/state-and-recovery.md)：离线复制、备份清单、恢复演练及覆盖范围。
- [完整流程实机验收](operations/2026-09-30-fullflow-acceptance.md)：共享部署重构后的 4 项 E2E 结果、回收核对与复跑步骤。
- [Tetragon 观测实机验收](operations/2026-09-30-observability-acceptance.md)：9 项真实采集、查询隔离、指标与故障恢复测试，以及 exporter EOF 修复。
- [观测补发与恢复](operations/2026-10-02-replay-recovery-acceptance.md)：持久补发、数据库引用、备份恢复和恢复后比赛的验收。
- [dsh 与 live E2E 一键验收](operations/2026-10-02-e2e-launchers.md)：模型网关、真实部署地址和受限 token 的配置及入口。
- [比赛定义](campaign-definition.md)：Campaign YAML。
- [API 安全](design/api-security.md)：session、opaque token、Agent 和服务身份。
- [准入与资源生命周期](design/competition-access-lifecycle.md)：比赛码、加入 token、接入包和归档清理。
- [场景编写](design/scenario-authoring.md)：赛题 bundle、HCL、canary 和 SLA。
- [仓库实施审查与跟踪](repository-review.md)：当前进度、验证记录、问题优先级和复验顺序。

`docs/archive/` 只保留历史记录，不描述当前接口。已删除的 headless dsh、旧 token、CTFd 同步和旧页面方案不再兼容。

## 部署图与演进方案

- [比赛模式、对局、重置与统一观测设计](design/2026-10-09-competition-modes-and-observation.md)：后续实施基线；Offensive 可选只读蓝队、Adversarial 防守蓝队，统一席位、计分、重置和 Docker/VM 观测；蓝队首版只交 writeup，尚未实施。

- [观测持久投递与引用登记](design/observation-delivery.md)：文件检查点、独立写入身份、历史 generation 引用和 Loki 重建语义。

- [部署与运行状态实施记录](design/2026-09-30-runtime-implementation.md)：已落地代码、自动化证据、清理语义变更和待实机验收边界。

- [代码组织、部署与运行状态设计](superpowers/specs/2026-09-30-code-organization-and-runtime-design.md)：基于 `fb118f2` 的设计提案；包含目标目录、实例上下文、数据归属、迁移边界与架构问题清单，尚未实施。
- [组织与运行状态实施批次](superpowers/plans/2026-09-30-code-organization-and-runtime.md)：各批文件范围、依赖与验收门槛；目录归位和真实数据迁移分开执行。
- [架构 Review 与修复优先级](design/architecture-review.md)：当前架构取舍、修复批次、依赖关系和验收门槛；与问题清单关联。
- [场景制品：多 substrate 与镜像供给](design/scenario-artifacts.md)：docker/VM 制品身份已在 sysbox 词汇内、OCI preflight 的不对称、摘要语义与"不做什么"；sysbox 侧请求见 [缺口同步](design/sysbox-gaps-and-sync.md) §7。
- [单机容器化部署架构](design/single-host-deployment.md)：现有容器、动态演练环境与持久化关系；虚线标注拟新增 OTel 和可选 SysArmor/VM 链路，不代表已实现。
