# 正在进行

只收录已开工且尚未验收完成的任务。一项任务一份文档，记录背景、范围、状态、下一步、PR 和完成条件；不写每日流水。

| 任务 | 状态 | 下一步 | PR |
| --- | --- | --- | --- |
| [身份与凭据归并](identity-access-consolidation.md) | PR 1 已合并；PR 2–5 已提交堆叠 PR，待评审 | 按顺序评审分析读取与管理 UI | [#41](https://git.pku.edu.cn/oslab/sysfield/pulls/41)、[#42](https://git.pku.edu.cn/oslab/sysfield/pulls/42) |
| [A/B 双榜与独立分析模块](ab-leaderboards.md) | PR 2–5 平台实现已提交分支；[计划](ab-implementation-plan.md)保留待验收边界 | 审查 PR 2–5，之后实施独立分析模块 PR 6 | [#43](https://git.pku.edu.cn/oslab/sysfield/pulls/43)、[#44](https://git.pku.edu.cn/oslab/sysfield/pulls/44) |
| [质量与架构改进](review-remediation.md) | 复核与分批方案完成，代码未实施 | 独立落实 race、静态检查、契约断言与回归测试 | 尚未创建 |
| [运行架构](runtime-architecture.md) | 目标架构已写定；[实施计划](runtime-implementation.md)列出差距与工作项。sysfield 的清单、放置、worker 栈已合入 `dev`；Sysbox：策略证据、授权核对、执行结束即关闭、Destroy 清点并处置未结动作已在其 `dev`（#96、#101、#99、#102、#103、#104）；双 worker 套件用新镜像重跑三次通过；F1 已合入（#52）；事故的端到端重现两层套件已合入，并由此修复了失败 Destroy 不关闭 Run 的缺陷（Sysbox #106） | 运行视图页面与选手失败原因（F2）；补全多宿主套件的正常路径与失败场景（F3） | [#52](https://git.pku.edu.cn/oslab/sysfield/pulls/52)、[#55](https://git.pku.edu.cn/oslab/sysfield/pulls/55)、Sysbox [#105](https://git.pku.edu.cn/oslab/sysbox/pulls/105)、[#106](https://git.pku.edu.cn/oslab/sysbox/pulls/106) |
| [Firecracker worker E2E](firecracker-workers.md) | 验收环境与套件完成；用含 Sysbox #99 至 #104 的镜像重跑三次通过（2026-11-17），只覆盖正常路径 | 全流程验收（实施计划 F3） | [#47](https://git.pku.edu.cn/oslab/sysfield/pulls/47) |

任务开工前记入 [ROADMAP](../ROADMAP.md)。验收完成后更新核心指南，在 [CHANGELOG](../CHANGELOG.md) 记录重要变化，删除该任务及索引行；过程留在 Git 和 PR，不建立 archive。
