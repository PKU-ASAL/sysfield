# 历史资料

本目录保留实现过程与验收依据，不作为当前运行指令。需要执行操作时先回到 [项目文档入口](../../README.md)。历史文件保留原有基线、测试数字和局限；新实现不会反向改写旧结论。

| 目录 | 内容 |
|---|---|
| `design/` | 当时的方案、评审和跨项目接口讨论 |
| `plans/`、`specs/` | 分步实施计划和设计规格 |
| `implementation/` | Match、flag、观测权限等阶段性落地记录 |
| `acceptance/` | 指定提交或镜像的测试、发布与实机验收报告 |
| `evidence/` | 验收报告引用的机器可读证据；不修改原始内容 |
| `reviews/` | 当时的仓库缺陷审查与修复跟踪 |
| `legacy/` | 已替换的旧架构、认证、Web、Agent 方案与被合并的操作/观测说明 |

查找历史问题时先确定文档记录的代码基线和日期，再对照现行 [架构](../architecture.md) 与 [运行指南](../operations.md)。

## 已整理的历史入口

历史资料统一放在本目录下，避免与当前指南混排：

- [实施计划](plans/README.md)与[评审索引](reviews/README.md)。
- [赛事材料](design/event-materials/README.md)及其历史版本，不是平台实现契约。
- [固定版本架构工作台](legacy/sysbox-cyberfield/README.md)，保留原品牌名和源码基线。

当前整理移入的记录：[观测阶段验收](acceptance/2026-10-16-observation-progress.md)、[存储进度计划](plans/2026-10-16-storage-model-progress.md)、[已交付参与模型](design/2026-10-16-participation-model.md)、[统一认证与管理工作区计划](plans/2026-11-10-unified-auth-and-operations.md)。
