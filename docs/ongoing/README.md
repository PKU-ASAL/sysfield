# 正在进行

只收录已开工且尚未验收完成的任务。一项任务一份文档，记录背景、范围、状态、下一步、PR 和完成条件；不写每日流水。

| 任务 | 状态 | 下一步 | PR |
| --- | --- | --- | --- |
| [身份与凭据归并](identity-access-consolidation.md) | PR 1 已合并；PR 2–5 分支实施与测试完成，待评审 | 复核管理接口与权限覆盖，后续接入分析读取/B 榜及 UI | 尚未创建 |
| [A/B 双榜与独立分析模块](ab-leaderboards.md) | PR 2–5 平台实现已提交分支；[计划](ab-implementation-plan.md)保留待验收边界 | 审查 PR 2–5，之后实施独立分析模块 PR 6 | 尚未创建 |
| [质量与架构改进](review-remediation.md) | 复核与分批方案完成，代码未实施 | 独立落实 race、静态检查、契约断言与回归测试 | 尚未创建 |
| [邀请导出工具](invitation-export.md) | 正式批量导出已存在，旧脚本用途待复核 | 确认是否仍有独立恢复需求，避免重复实现 | 尚未创建 |

任务开工前记入 [ROADMAP](../ROADMAP.md)。验收完成后更新核心指南，在 [CHANGELOG](../CHANGELOG.md) 记录重要变化，删除该任务及索引行；过程留在 Git 和 PR，不建立 archive。
