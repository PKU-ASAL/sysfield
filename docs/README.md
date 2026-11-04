# 文档导航

## 当前实现

| 文档 | 内容 |
| --- | --- |
| [架构](architecture.md) | monorepo 边界、控制面、资源执行和观测契约 |
| [前端设计与开发](frontend.md) | website、benchmark、match 的目录、样式、内容与测试 |
| [比赛模型](competition.md) | Campaign、Match、Assignment、席位与权限 |
| [比赛运行](campaign.md) | 管理员组织比赛的操作流程 |
| [运维](operations.md) | 实例配置、发布、观测存储、备份和恢复 |
| [赛题贡献](scenarios.md) | 不可变 bundle、导入与制品预检 |
| [部署入口](../deploy/README.md) | Compose 与实例边界 |
| [E2E](../tests/e2e/README.md) | 隔离宿主验收要求 |
| [benchmark 发布](../tools/benchmark-publisher/README.md) | 经审核的公开 JSON 离线发布 |

API 以 [比赛 API](../services/match/api/cyberfield.v1.yaml) 和 [Sysbox 契约](../services/match/api/sysbox.v1.yaml) 为准。公共赛事文案不代替权限和计分契约。

## 规划、说明与历史

- [roadmap](roadmap/README.md)：目标与未完成事项，不能据此宣称功能已上线。
- [archive](archive/README.md)：历史方案、验收与评审，保留当时的路径、命令和测试结论。
- `reviews/`、`platform-repair-20261019.md`：指定日期的审查记录，不是现行运维手册。
- `superpowers/plans/`：实施过程记录，当前行为仍以上表为准。
- `doc/`：赛事宣发与赛制材料，`doc/versions/` 为历史稿件。
- [架构工作台](sysbox-cyberfield/README.md)：有版本边界的交互讲解，不反映实时实例状态。

更新规则：行为变化同步对应现行指南；历史记录只补充状态或指向，不改写原始证据。不要用全局替换把兼容 CLI、数据库身份、环境变量或历史路径改成新品牌。
