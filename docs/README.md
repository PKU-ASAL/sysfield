# 文档导航

本页是唯一分类入口。每份指南描述所在分支的实现；代码合入、实际部署和实机验收是不同状态。公开网站与 Benchmark 在独立的 `sysevolve-project-page` 仓库维护。

## 按问题进入

### 理解系统

| 问题 | 文档 | 内容 |
| --- | --- | --- |
| 系统由哪些部分组成？ | [架构](architecture.md) | 模块边界、运行结构与关键不变量 |
| sysfield 与 Sysbox 的职责怎么分？ | [边界](boundaries.md) | 两个权威、跨边界动词、概念对照与单宿主模型 |
| 比赛、Match、Assignment 和席位是什么关系？ | [比赛模型](competition.md) | 账号、Match、Assignment、席位与授权 |
| 一场比赛如何从建赛走到归档？ | [比赛运行](campaign.md) | 生命周期、赛题顺序、解锁与切换 |
| 分数、审计与队伍进度如何产生？ | [计分与审计](scoring-and-audit.md) | 提交处理、审计、检查点与分页导出 |
| 赛题 bundle 如何编写和导入？ | [赛题编写](scenarios.md) | bundle、导入、预检与支持范围 |

### 部署与运维

| 问题 | 文档 | 内容 |
| --- | --- | --- |
| 如何准备和启动实例？ | [部署与配置](deployment.md) | 宿主准备、初始化、域名与旧实例迁移 |
| 日常如何备份、恢复和排障？ | [日常运维](operations.md) | 运行实例、比赛操作、诊断、导出、备份与账号凭据 |
| 环境卡住时按什么规则处置？ | [卡住处置合同](stuck-handling.md) | 时间预算、诊断 → 动作、人工收尾 |
| 多 worker 如何放置和清理？ | [多宿主运行](distributed-runtime.md) | worker 网关、子网库存、放置与清理证据 |
| 观测如何授权、存储和导出？ | [观测与存储](observation.md)、[证据导出](evidence-export.md) | canonical 归档、磁盘安全、快照与核验 |

### 开发与验证

| 问题 | 文档 | 内容 |
| --- | --- | --- |
| 前端如何组织？ | [前端](frontend.md) | 路由、数据请求、组件与主题 |
| 改完代码该跑什么？ | [测试与验收](testing.md) | 验证分层、真实数据面规则与安全清理 |
| 有哪些真实套件、各需要什么条件？ | [E2E 测试地图](../tests/e2e/README.md) | 套件清单、Makefile 入口、前置条件 |
| 生产事故如何复现和防止回归？ | [事故记录](incidents/README.md) | 真实事故、故障模式矩阵与回归入口 |

### 工作状态

| 入口 | 只记录什么 |
| --- | --- |
| [进行中](ongoing/README.md) | 已开工任务的范围、进度、PR 和完成条件 |
| [路线图](ROADMAP.md) | 尚未开工的缺口、依赖与验收条件 |
| [变更记录](CHANGELOG.md) | 重要行为变化、兼容影响与追溯基线 |

## 契约与局部资料

- [比赛 API](../services/match/api/sysfield.v1.yaml)、[Sysbox 契约](../services/match/api/sysbox.v1.yaml)：字段、操作和协议。
- [UI 组件](../apps/match/src/components/ui/README.md)：组件来源与局部 API。
- [Tetragon 集成](../integrations/tetragon/README.md)、[采集策略](../deploy/config/tetragon/README.md)：固定观测源与覆盖范围。
- [VM 部署](../deploy/optional/vm/README.md)、[VM 接入](../deploy/optional/vm/README.wireguard.md)：可选后端的准备与限制。
- [基础设施](../deploy/infrastructure/panabit/README.md)、[工具容器](../deploy/tools/dsh/web/README.md)：独立部署的外围组件。

赛题 bundle 说明和运行文本保留在对应目录，不计入核心指南，也不在这里逐文件列举。

## 维护规则

- 每个主题只保留一个权威说明；其他位置链接，不复制完整流程。
- `docs/` 只保留核心指南、本页、ROADMAP、CHANGELOG，以及 `ongoing/`（任务）和 `incidents/`（真实事故）两个子目录。
- 已完成任务删除 ongoing 文档；行为变化写入 CHANGELOG；真实事故只保留仍有指导价值的机制、判定和回归。
- 历史过程从 Git 与 PR 追溯，不维护 archive 或纯跳转页。
- 修改后运行 `pnpm check:docs`；脚本只验证本地链接与片段，不证明外部网址或线上行为。

新贡献者先读[贡献指南](../CONTRIBUTING.md)和架构；组织者从比赛模型开始；运维人员从部署指南开始。
