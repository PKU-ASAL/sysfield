---
title: CI 工作流
description: 当前工作流的触发条件与职责。
---

# 工作流如何触发

> **WIP**：本页随 CI 接入持续修订，服务器派发和分支保护尚未验收；以 `.gitea/workflows` 中的工作流文件为准。

本页描述仓库当前的工作流。事件决定何时生成任务，`runs-on` 决定哪些 runner 可以领取任务，`needs` 决定 job 之间的先后关系。工作流成功与分支允许合并是不同判断，后者还取决于服务器上的保护规则。

## Push 和 PR

[test.yaml](../../.gitea/workflows/test.yaml) 对 push 和 pull_request 触发，没有分支或路径过滤。同一次分支更新可能产生 push 和 PR 两次运行，纯文档变更也会生成完整的工作流。

| Job | 执行内容 | 标签 | 依赖 |
| --- | --- | --- | --- |
| `docs` | 文档检查器测试、文档链接 | `ubuntu-latest` | 无 |
| `test` | Go 格式、vet、服务模块测试、PostgreSQL 集成 | `ubuntu-latest` | 无 |
| `scenario-scripts` | Python 与 E2E harness 单测 | `ubuntu-latest` | 无 |
| `web` | 前端格式、lint、类型、构建、Playwright | `ubuntu-latest` | 无 |
| `e2e-platform` | flow → access → observability → recovery | `[self-hosted, sysfield-e2e]` | `test`、`scenario-scripts` |

前四个 job 在资源允许时可以并行。E2E 只等待 Go 和 Python job，因此文档或前端失败并不会通过依赖关系阻止 E2E 启动。E2E 的普通步骤顺序执行，前一步失败后，后续未执行的套件没有验证结论。

Go 普通测试没有设置数据库 URL，数据库测试可能跳过；后面的集成步骤显式设置 URL 并执行 PostgreSQL 包。二者不能合并解释成“普通单测已经覆盖数据库”。前端步骤先构建一次，Playwright 的 [webServer 配置](../../apps/match/playwright.config.ts)还会再次构建。

## 定时和手动 dsh 验收

[e2e-dsh.yaml](../../.gitea/workflows/e2e-dsh.yaml) 在 UTC 02:00 定时触发，也支持 `workflow_dispatch`。实际定时执行还取决于 Forgejo 的调度及仓库状态，不能仅凭 cron 声明认定每天已执行。

该 job 使用同一个 E2E 标签，构建 headless dsh 镜像后运行模型驱动验收。所需镜像、凭据和环境见[E2E 地图](../../tests/e2e/README.md)。工作流没有 release 事件；注释中的 nightly/release 不代表发布时会自动触发。

## 当前自动化的边界

两份工作流都在失败时调用 `make e2e-clean`。这个步骤不是完整的宿主释放证明，也未定义独立的取消恢复流程；清理能力以[测试指南](../README.md#安全清理范围)为准。

工作流没有声明跨运行互斥、显式 job 超时、统一报告上传或最终汇总检查。一个 job 内串行不等于不同 PR、nightly 和人工运行之间也串行。真实环境仍必须满足[串行与宿主归属要求](../README.md#原则)。

当前 YAML 也不证明任何检查已经配置成服务器端 required check。验收合并门禁时，需要检查实际状态名称、失败和取消如何上报，以及分支保护是否拒绝缺失结果。

## 接入新的普通 runner

普通 runner 的配置标签是 `sysfield-ci`，不会匹配当前的 `ubuntu-latest` 或 E2E 标签。接入应先用轻量任务验证服务器派发、checkout、Actions 获取、数据库服务和缓存，再迁移普通 job。不要给普通 runner 添加 E2E 标签来解除排队。

现有数据库 job 使用 `localhost:5432`。迁入容器执行环境时，需要实测 job 与 PostgreSQL service 的网络关系，并据此修改连接配置；不能假定它与宿主执行模式相同。

按变更选择检查、减少重复触发和建立汇总门禁属于[下一阶段改造](adoption-plan.md)，尚未在当前工作流中实现。
