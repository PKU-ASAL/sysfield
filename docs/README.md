---
title: 文档导航
description: 按角色和任务进入 sysfield 文档的唯一入口，含推荐阅读路径。
---

# 文档导航

本页是唯一分类入口。每份指南描述所在分支的实现；代码合入、实际部署和实机验收是不同状态。公开网站与 Benchmark 在独立的 `sysevolve-project-page` 仓库维护。

## 目录结构

| 目录 | 放什么 | 回答的问题 |
| --- | --- | --- |
| `get-started/` | 第一次把系统跑起来的最短路径 | 怎么部署出一个能用的实例？ |
| `concepts/` | 系统怎么设计、为什么这样 | 状态归谁、边界在哪、行为约束是什么？ |
| `guides/` | 按任务组织的操作步骤 | 我要做 X，怎么做？ |
| `runbooks/` | 出问题时的处置手册 | 环境卡住、资源不足怎么办？ |
| `reference/` | 查表式资料：配置、迁移、契约 | 某个变量、某个迁移、某个扣分档位是什么？ |
| `development/` | 开发某一部分时的约定 | 前端怎么组织？ |
| `agents/` | 编码代理的标准、子系统地图、经验 | 改某个子系统前读什么？ |
| `project/` | 路线图、变更记录、事故 | 在做什么、变了什么、出过什么事？ |

测试与 CI 文档跟代码放在一起：[tests/README.md](../tests/README.md)、[tests/ci/](../tests/ci/README.md)、[tests/e2e/README.md](../tests/e2e/README.md)；两条弹性 E2E 的思路、步骤与验收记录见[完整版报告](../tests/e2e/reports/elastic-full.md)和[快速版报告](../tests/e2e/reports/elastic-fast.md)。

## 推荐阅读路径

**第一次接触**：[架构](concepts/architecture.md) → [职责边界](concepts/boundaries.md) → [比赛模型](concepts/competition-model.md)。

**部署一套实例**：[单机](get-started/single-host.md)或[分布式](get-started/distributed.md) → [部署与配置](guides/deploy.md) → [配置参考](reference/configuration.md)。

**办一场比赛**：[运行一场比赛](guides/run-a-competition.md) → [赛题编写](guides/scenarios.md) → [检测与评分](guides/detector-and-scorer.md)。

**排障**：[环境卡住](runbooks/stuck-environments.md) → [资源不足](runbooks/resource-shortage.md) → [事故记录](project/incidents/README.md)。

**改代码**：[AGENTS.md](../AGENTS.md) → [子系统地图](agents/subsystems.md) → [代码标准](agents/code-standards.md) → [测试与验收](../tests/README.md)。

## 按问题进入

### 开始使用

| 问题 | 文档 |
| --- | --- |
| 单机怎么起？ | [单机部署](get-started/single-host.md) |
| 一台控制面加若干台 worker 怎么起？ | [分布式部署](get-started/distributed.md)（最短路径加三机详解） |

### 理解系统

| 问题 | 文档 |
| --- | --- |
| 系统由哪些部分组成？ | [架构](concepts/architecture.md) |
| sysfield 与 Sysbox 的职责怎么分？ | [职责边界](concepts/boundaries.md) |
| 比赛、Match、Assignment、席位的关系？ | [比赛模型](concepts/competition-model.md) |
| 分数、审计、A/B 榜怎么产生？ | [计分与审计](concepts/scoring-and-audit.md) |
| 环境怎么分配到 worker，子网、网关、清理证据？ | [worker 与放置](concepts/workers-and-placement.md) |
| 观测怎么授权、存储、导出？ | [观测](concepts/observation.md) |
| 检测服务与评分器怎么协作？ | [检测服务](concepts/detection.md) |

### 操作与运维

| 任务 | 文档 |
| --- | --- |
| 准备宿主、初始化、域名、私有输入 | [部署与配置](guides/deploy.md) |
| 升级、回滚、迁移 | [升级与回滚](guides/upgrade.md) |
| 配置公开入口与独立域名 | [Web 入口](guides/web-entrance.md) |
| 建赛、开赛、重置、关赛、日常操作 | [运行一场比赛](guides/run-a-competition.md) |
| 增加、停用、退役 worker，重置到指定 worker | [worker 管理](guides/workers.md) |
| 部署检测与评分服务，签发凭据 | [检测与评分](guides/detector-and-scorer.md) |
| 观测证据的核验与导出 | [观测证据](guides/observation-evidence.md) |
| 备份与恢复 | [备份与恢复](guides/backup-restore.md) |
| 编写、导入、预检赛题 | [赛题编写](guides/scenarios.md) |

### 处置与参考

| 问题 | 文档 |
| --- | --- |
| 环境卡住 | [卡住的环境](runbooks/stuck-environments.md) |
| 环境因资源不足起不来 | [资源不足](runbooks/resource-shortage.md) |
| 某个环境变量、配置实例 | [配置参考](reference/configuration.md) |
| `./sysfield` 有哪些子命令 | [命令行参考](reference/cli.md) |
| 迁移编号与生产约束 | [迁移表](reference/migrations.md) |
| 蓝队扣分档位与链路 | [蓝队告警扣分契约](reference/blue-team-penalty-contract.md) |
| 接口字段与协议 | [比赛 API](../services/match/api/sysfield.v1.yaml)、[Sysbox 契约](../services/match/api/sysbox.v1.yaml) |

### 开发与验证

| 问题 | 文档 |
| --- | --- |
| 前端如何组织？ | [前端](development/frontend.md) |
| 改完代码该跑什么？ | [测试与验收](../tests/README.md) |
| CI 哪些结果支持合并？ | [CI 指南](../tests/ci/README.md) |
| 有哪些真实套件、各需要什么条件？ | [E2E 测试地图](../tests/e2e/README.md) |
| 编码代理的规则与经验 | [AGENTS.md](../AGENTS.md)、[子系统地图](agents/subsystems.md)、[代码标准](agents/code-standards.md)、[经验](agents/lessons.md) |

### 项目状态

| 入口 | 只记录什么 |
| --- | --- |
| [路线图](project/roadmap.md) | 进行中的任务与尚未开工的缺口 |
| [变更记录](project/changelog.md) | 重要行为变化、兼容影响与追溯基线 |
| [事故记录](project/incidents/README.md) | 真实事故、故障模式矩阵与回归入口 |

## 写文档的约定

- 每页顶部有 `title` 和不超过 80 字的 `description` 前置信息，`pnpm check:docs` 会检查。
- 一个事实只在一处说明，其他页链接过去。
- 改变职责、接口、状态转移、兼容规则或失败行为的 PR，同时更新所属页面。
