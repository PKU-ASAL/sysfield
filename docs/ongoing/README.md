# 正在进行

只收录已开工且尚未验收完成的任务。一项任务一份文档，记录背景、范围、状态、下一步、PR 和完成条件；不写每日流水。

| 任务 | 状态 | 下一步 | PR |
| --- | --- | --- | --- |
| [身份与凭据归并](identity-access-consolidation.md) | PR 1 已合并；PR 2–5 已提交堆叠 PR，待评审 | 按顺序评审分析读取与管理 UI | [#41](https://git.pku.edu.cn/oslab/sysfield/pulls/41)、[#42](https://git.pku.edu.cn/oslab/sysfield/pulls/42) |
| [A/B 双榜与独立分析模块](ab-leaderboards.md) | PR 2–5 平台实现已提交分支；[计划](ab-implementation-plan.md)保留待验收边界 | 审查 PR 2–5，之后实施独立分析模块 PR 6 | [#43](https://git.pku.edu.cn/oslab/sysfield/pulls/43)、[#44](https://git.pku.edu.cn/oslab/sysfield/pulls/44) |
| [质量与架构改进](review-remediation.md) | 复核与分批方案完成，代码未实施 | 独立落实 race、静态检查、契约断言与回归测试 | 尚未创建 |
| [运行架构](runtime-architecture.md) | 事故链的修复、独立 Sysbox、失败重试、状态展示与端到端套件都已合入两边的 `dev`；[实施计划](runtime-implementation.md)列出验证范围与剩余项 | 收拢 Sysbox 用词与诊断脚本；Sysbox 一侧的清点合并与残留缺口；升级演练 | 见实施计划 |
| [Firecracker worker E2E](firecracker-workers.md) | 完成条件已满足：全流程与失败场景套件在真实双 worker 上通过，证据被验收清单接受（[#61](https://git.pku.edu.cn/oslab/sysfield/pulls/61)、[#62](https://git.pku.edu.cn/oslab/sysfield/pulls/62)） | 把仍有用的布局说明并入[测试与验收](../testing.md)后删除本任务文档 | [#47](https://git.pku.edu.cn/oslab/sysfield/pulls/47) |

任务开工前记入 [ROADMAP](../ROADMAP.md)。验收完成后更新核心指南，在 [CHANGELOG](../CHANGELOG.md) 记录重要变化，删除该任务及索引行；过程留在 Git 和 PR，不建立 archive。
