# 文档导航

这里的指南描述当前分支的实现。main 是主线基线，dev 和未合并 PR 的改动不能自动视为 main 能力；历史验收也不代表当前部署已通过。

## 从你的任务开始

| 想做什么 | 阅读顺序 |
| --- | --- |
| 了解项目 | [项目概览](../README.md) → [架构](architecture.md) → [比赛模型](competition.md) |
| 开发或提交 PR | [贡献指南](../CONTRIBUTING.md) → [前端指南](frontend.md)或相关模块 README |
| 拆分应用或跨服务器部署 | [应用部署](app-deployment.md) |
| 部署服务 | [部署指南](../deploy/README.md) → [观测存储](observation-storage.md) → [运维](operations.md) |
| 组织比赛 | [比赛模型](competition.md) → [比赛运行](campaign.md) |
| 制作赛题 | [赛题贡献](scenarios.md) → 具体 bundle 的说明 |
| 公开网站与评测 | 已迁至独立的 `sysevolve-project-page` 仓库 |
| 升级或排障 | [命名兼容](compatibility.md) → [运维](operations.md) → [API 契约](../services/match/api/sysfield.v1.yaml) |

## 契约与专项指南

- [比赛 API](../services/match/api/sysfield.v1.yaml)、[Sysbox 契约](../services/match/api/sysbox.v1.yaml)：请求、响应及错误边界。
- [管理员队伍进度](team-progress.md)：分页矩阵、逐题泳道、提交记录和当前页导出。
- [并发提交与审计](submission-audit.md)：队伍预算、短事务、持久记录和管理员查询。
- [比赛 UI 组件](../apps/match/src/components/ui/README.md)：本地目录、引用与来源。
- [观测源集成](../integrations/tetragon/README.md)、[采集策略](../deploy/config/tetragon/README.md)：固定版本源与覆盖范围。
- [VM 部署](../deploy/optional/vm/README.md)、[WireGuard VM 范围](../deploy/optional/vm/README.wireguard.md)：可选部署，不能用默认镜像标签推断能力。
- [E2E 验收](../tests/e2e/README.md)：与单元/浏览器预览测试不同的宿主要求。
- [独立工具容器](../deploy/tools/dsh/web/README.md)：不属于平台控制面。

- [多宿主机集中控制面实施方案](archive/plans/2026-11-11-multi-host-control-plane.md)：待实施需求、目标 schema、跨仓库契约及 PR 路线，不代表现有能力。

- [L3 全环境溯源导出](l3-forensics-export.md)：WAF、蜜罐日志与录像、应用日志及 canonical。
- [L5 全环境溯源导出](l5-forensics-export.md)：WAF、蜜罐全会话与派生回放、27 节点日志及 canonical。

## 状态与资料边界

| 类型 | 位置 | 如何使用 |
| --- | --- | --- |
| 未来工作 | [roadmap](roadmap/README.md) | 仅记录尚缺能力与验收条件 |
| 历史方案与证据 | [archive](archive/README.md) | 保留原基线，不直接执行旧命令 |
| 早期实施记录 | [归档计划](archive/plans/README.md)、[归档评审](archive/reviews/README.md) | 仅供追溯，不是现行指南 |
| 赛事材料 | [归档赛事材料](archive/design/event-materials/README.md) | 宣发/拟议赛制，不等同自动计分实现 |
| 固定版本讲解 | [归档架构工作台](archive/legacy/sysbox-cyberfield/README.md) | 解释参考基线，不显示实时运行状态 |

文档的权威位置和更新规则见[贡献指南](../CONTRIBUTING.md#文档维护)。新增指南需登记到本页；重复内容优先改为链接。
