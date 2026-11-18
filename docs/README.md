# 文档导航

本页是唯一分类入口。指南描述所在分支的实现；代码合入、实际部署和实机验收是不同状态。公开网站与 Benchmark 在独立的 `sysevolve-project-page` 仓库维护。

## 核心指南

| 分类 | 指南 | 内容 |
| --- | --- | --- |
| 系统 | [架构](architecture.md) | 模块边界、运行结构与关键不变量 |
| 系统 | [Sysbox 与 sysfield 边界](boundaries.md) | 两个权威、四个跨边界动词、概念对照与单宿主部署模型 |
| 比赛 | [比赛模型](competition.md) | 账号、Match、Assignment、席位和授权 |
| 比赛 | [比赛运行](campaign.md) | 建赛、生命周期、赛题发布顺序与解锁 |
| 赛题 | [赛题编写](scenarios.md) | bundle、导入、预检与支持范围 |
| 部署 | [部署与配置](deployment.md) | 宿主准备、初始化、域名与旧实例迁移 |
| 运维 | [日常运维](operations.md) | 备份、恢复、排障与私有输入 |
| 运维 | [卡住处置合同](stuck-handling.md) | 时间预算、诊断动作与人工收尾步骤 |
| 运维 | [多宿主运行](distributed-runtime.md) | worker 网关、子网库存与清理证据 |
| 观测 | [观测与存储](observation.md) | 授权、canonical、磁盘安全与压缩 |
| 观测 | [证据导出](evidence-export.md) | 增量日志、L3/L5 快照、核验与限制 |
| 计分 | [计分与审计](scoring-and-audit.md) | 提交处理、审计、队伍进度和分页导出 |
| 开发 | [前端](frontend.md) | 路由、数据请求、组件与主题 |
| 验证 | [测试与验收](testing.md) | 单元、数据库、浏览器与真实数据面验证 |

新贡献者先读[贡献指南](../CONTRIBUTING.md)和架构；组织者从比赛模型开始；运维人员从部署指南开始。

## 契约与局部资料

- [蓝队告警扣分契约](blue-team-penalty-contract.md)：窗口结算、B 榜分数范围、版本轮询和扣分导出接口。

- [比赛 API](../services/match/api/sysfield.v1.yaml)、[Sysbox 契约](../services/match/api/sysbox.v1.yaml)：字段、操作和协议。
- [UI 组件](../apps/match/src/components/ui/README.md)：组件来源与局部 API。
- [Tetragon 集成](../integrations/tetragon/README.md)、[采集策略](../deploy/config/tetragon/README.md)：固定观测源与覆盖范围。
- [VM 部署](../deploy/optional/vm/README.md)、[VM 接入](../deploy/optional/vm/README.wireguard.md)：可选后端的准备与限制。
- [基础设施](../deploy/infrastructure/panabit/README.md)、[工具容器](../deploy/tools/dsh/web/README.md)：独立部署的外围组件。

赛题 bundle 说明和运行文本保留在对应目录，不计入核心指南，也不在这里逐文件列举。

## 工作状态

| 入口 | 只记录什么 |
| --- | --- |
| [进行中](ongoing/README.md) | 已开工任务的范围、进度、PR 和完成条件 |
| [路线图](ROADMAP.md) | 尚未开工的缺口、依赖与验收条件 |
| [变更记录](CHANGELOG.md) | 重要变化、兼容影响与历史追溯基线 |

任务完成后更新核心指南和变更记录，删除 ongoing 文档。历史过程从 Git 和 PR 追溯，不维护 archive 或兼容跳转页；维护规则见[贡献指南](../CONTRIBUTING.md#文档维护)。
