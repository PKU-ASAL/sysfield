# 正在进行

只收录已开工且尚未验收完成的任务。一项任务一份文档，记录背景、范围、状态、下一步、PR 和完成条件；不写每日流水。

| 任务 | 状态 | 下一步 | PR |
| --- | --- | --- | --- |
| [Objective 扣减](objective-score-adjustments.md) | 实施中 | 回归、接口和存储扩展 | 未创建 |
| [身份与凭据归并](identity-access-consolidation.md) | PR 1 已合并；PR 2–5 已提交堆叠 PR，待评审 | 按顺序评审分析读取与管理 UI | [#41](https://git.pku.edu.cn/oslab/sysfield/pulls/41)、[#42](https://git.pku.edu.cn/oslab/sysfield/pulls/42) |
| [A/B 双榜与独立分析模块](ab-leaderboards.md) | PR 2–5 平台实现已提交分支；[计划](ab-implementation-plan.md)保留待验收边界 | 审查 PR 2–5，之后实施独立分析模块 PR 6 | [#43](https://git.pku.edu.cn/oslab/sysfield/pulls/43)、[#44](https://git.pku.edu.cn/oslab/sysfield/pulls/44) |
| [质量与架构改进](review-remediation.md) | 复核与分批方案完成，代码未实施 | 独立落实 race、静态检查、契约断言与回归测试 | 尚未创建 |
| [Firecracker worker E2E](firecracker-workers.md) | 底座、控制面登记和 worker 侧安装已完成，两台 guest 的 Sysbox agent 在线；控制面接线、readiness 套件、观测读取和双 worker 验收未完成 | 控制面接线（步骤 2）：worker 上的接入网关与库存，Compose 传入多宿主变量 | [#47](https://git.pku.edu.cn/oslab/sysfield/pulls/47) |
| [邀请导出工具](invitation-export.md) | 正式批量导出已存在，旧脚本用途待复核 | 确认是否仍有独立恢复需求，避免重复实现 | 尚未创建 |

任务开工前记入 [ROADMAP](../ROADMAP.md)。验收完成后更新核心指南，在 [CHANGELOG](../CHANGELOG.md) 记录重要变化，删除该任务及索引行；过程留在 Git 和 PR，不建立 archive。
