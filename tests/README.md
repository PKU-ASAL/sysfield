---
title: 测试与验收
description: 验证分层、真实数据面规则、清理要求，以及改完代码该跑什么。
---

# 测试与验收

本文帮助你在本地选择验证层、准备真实环境并安全清理资源。CI 的触发、证据判定与 runner 运维见 [CI 指南](ci/README.md)；具体套件、前置条件与命令见[E2E 测试地图](e2e/README.md)，真实事故与回归对照见[事故记录](../docs/project/incidents/README.md)。

## 原则

- 每一层只证明它实际执行过的内容。跳过、取消、排队或未调度都不算通过。
- 真实数据面验收只在归属明确、空闲的隔离宿主上串行运行；不能继承生产状态，也不能与另一组数据面并行。
- 测试只操作自己创建并带标签的资源。没有识别出归属时，拒绝删除，而不是按名字或前缀猜测。
- 日志、报告和证据中不出现 team token、API token、WireGuard 私钥或 flag 原文。

## 选择验证层

| 变更范围 | 验证 | 不能替代 |
| --- | --- | --- |
| 文档 | `pnpm check:docs` | 任何运行行为 |
| 前端或共享包 | `pnpm build`、`pnpm check`、`pnpm lint` | 真实数据面 |
| 比赛 UI | `pnpm --filter @sysfield/match test:browser`、`format:check` | 真实 WireGuard/浏览器以外的链路 |
| Go 服务 | `make build-binary`、`make test-unit`；并发代码加 `go test -race` | 数据库、容器、网络 |
| 数据库与迁移 | `make test-db`；必要时 `make test-integration` | Sysbox、观测源 |
| OpenAPI/消费端 | `make test-contract` | 适配器对接真实 Sysbox |
| Python/测试编排 | `python3 -m pytest tests/python tests/e2e/unit -q`（`make test-module` 另含 `services/detection/tests`） | 真实环境 |
| 真实单机数据面 | 对应的 `make e2e-*` | 多 worker 放置 |
| 多宿主 | `make e2e-multihost*`、`make e2e-worker-admission` | 生产规模与物理机 provider |

`make build` 构建当前实例启用服务的容器镜像；`make build-binary` 输出本地 Go 命令到 `bin/`，`make build-web` 构建本地前端静态产物；`make check` 运行 Go vet、前端 lint/格式/类型与文档检查。这些构建和静态检查都不能代替数据库、浏览器或真实环境测试。

`make test-db` 创建并回收一次性 PostgreSQL，不使用部署 `.env`；被跳过的集成测试不构成数据库验证。

## 真实数据面

部署复用 `deploy/compose.yaml`，测试 overlay 为 `tests/e2e/compose.override.yaml`，静态参数在 `tests/e2e/env/`。每次运行使用唯一 Compose project、动态端口、tmpfs 数据与唯一 campaign ID。

- **唯一 mock 是 OAuth/UAAA 上游。** sysfield-match、PostgreSQL、Sysbox、Docker topology、WireGuard、赛题、team token、接入包、Agent token、提交、计分、排行榜、归档清理全部使用真实实现。
- **单机套件**需要 Docker、Sysbox、WireGuard 与 `/dev/net/tun`；部分需要 root 管理数据面。已有 `cfwg0` 时 `Stack.start()` 拒绝启动，避免与开发平台冲突。
- **多宿主套件**要求控制面在本机、执行宿主是 Firecracker guest，每台 guest 运行完整 Sysbox；需要 KVM、运维预先创建的管理桥与 TAP、worker 内核/rootfs 制品，以及描述这些内容的私有 `E2E_WORKER_LAB`（示例见 `tests/e2e/env/worker-lab.example.json`）。多宿主套件不需要 root。guest 没有 KVM，只能运行 Docker 赛题。
- **磁盘压力**：worker lab 的 `run_root` 不要与其他负载争用。该盘繁忙时 worker 的 Sysbox 会停顿到执行授权过期，Apply 被取消；运行前查看 `/proc/pressure/io`。
- **dsh 套件** 需要 `sysfield-dsh-headless:test` 与模型凭据；仓库根存在 `.env.dsh` 时目标自动加载。`E2E_DEPLOY_DRIVER=reference` 只用于接线冒烟，不是验收结论。
- **挂载配置可读**：`deploy/config` 会以只读方式挂给 Loki、Prometheus 与 Grafana。检出时若 umask 是 077，文件为 0600，容器用户无法读取并会崩溃重启；套件在 compose 启动前检查并提示 `chmod -R a+rX deploy/config`。
- **失败保留现场**：调试时设置 `E2E_KEEP_STACK=1` 保留失败栈、比赛和 topology；默认自动归档并删除容器、网络与临时卷。调试完成后必须手动归档/销毁。真实套件失败时先捕获诊断，再决定是否停止栈。

多宿主的 worker 契约、网关、子网库存与清理证据见[多宿主运行](../docs/concepts/workers-and-placement.md)；弹性扩容全流程的设计见 [elastic.md](e2e/elastic.md)。

## 套件与事故

套件按“跑它需要什么”分为单机、多宿主、私有/压力、外部端点；完整清单、命令和前置条件见[E2E 测试地图](e2e/README.md)。新增套件时：

1. 选择环境类别；文件名表达主题，不按事故或日期命名。
2. 在 Makefile 加 target，在测试地图加一行；真实套件串行运行。
3. 如果来自真实事故，在[事故记录](../docs/project/incidents/README.md)加一条，并把回归入口写清楚。
4. 断言控制面状态（apply 状态、诊断、generation、错误码），区分“等待/重试”和“失败”。

## CI 与显式套件

CI 事件、job 依赖和当前自动执行范围统一见[工作流说明](ci/workflows.md)，结果如何解释见[验证标准](ci/verification.md)。私有 daemon、容量采样、soak、VM 与 live 套件只在显式启用时运行；它们的通过只对那次运行有效。

## 数据库与 B 榜闭环

`services/match/internal/adapter/postgres/bscore_test.go` 中的 `TestBScoreObjectiveUpdateThroughHTTP` 使用真实 HTTP server、服务凭据、PostgreSQL 和生产共用的定时 runner，通过 POST 发布比例并轮询 GET snapshot，不手动触发 Tick。它覆盖环境默认、objective 覆盖、恢复默认、显式 0%、幂等冲突、跨比赛重放与撤销拒绝。

奖励由确定性数据库夹具准备，generation 切换也由夹具设置；该测试不证明真实 reset、Sysbox/WireGuard、双 Firecracker 或外部分析检测链路通过。它随 `make test-db` 执行；B 榜页面另有 production-preview 浏览器测试。

## 安全清理范围

`make e2e-clean` 只删除严格匹配生成格式的 E2E Compose 项目标签资源；清单读取失败时不开始删除。正常停止容器后再删除，允许 WireGuard 清理防火墙规则。没有该标签的 Sysbox 动态容器、网络和共享 dsh 网络会保留。

需要时先按已知的精确 topology 做归档/销毁，再清理 Compose 栈；不得按全局 `cf-` 前缀批量删除。命令成功只代表其项目标签资源清理完成，不代表未标记的动态环境全部释放。
