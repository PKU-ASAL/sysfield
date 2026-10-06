# 2026-10-07 review 修复验收

## 范围与交付

本轮修复五项 review 缺陷，并完成针对性的领域、存储和前端边界整理。

| PR | 内容 |
| --- | --- |
| [#32](https://git.pku.edu.cn/oslab/cyberfield/pulls/32) | 挂载环境节点资源清单，区分失败、空数据和身份错配 |
| [#33](https://git.pku.edu.cn/oslab/cyberfield/pulls/33) | 生命周期 CAS 状态与事件同事务提交 |
| [#34](https://git.pku.edu.cn/oslab/cyberfield/pulls/34) | 补齐 17 个 API 操作与双向漂移检查 |
| [#35](https://git.pku.edu.cn/oslab/cyberfield/pulls/35) | 平台管理业务迁入 features，精简 app 路由层 |
| [#36](https://git.pku.edu.cn/oslab/cyberfield/pulls/36) | 切题应用用例、可靠撤销、持久暂停与恢复 |
| [#37](https://git.pku.edu.cn/oslab/cyberfield/pulls/37) | HTTP 与 PostgreSQL DTO/错误解耦 |
| [#38](https://git.pku.edu.cn/oslab/cyberfield/pulls/38) | 真实项目指南、ESLint/Prettier、CI 与维护规范 |

## 已完成验证

- 全新 PostgreSQL 16 数据库上执行最终组合版本 `go test ./... -count=1`，全部通过；测试数据库通过临时 tmpfs 容器提供，未使用生产库。
- `go vet ./...`、activate/reconcile/access 的 `go test -race` 全部通过。
- `make check` 通过：Go vet、ESLint（零 warning）、Prettier、TypeScript。
- 锁文件干净安装 `npm --prefix web ci` 后，lint、format:check、生产 build 均通过。
- 最终前端组合版本 Playwright 82 项全部通过。包括节点清单、错误/空数据、迟到响应、平台管理员操作、认证自动选择防重入及手动选择。
- Python CLI/harness 单元测试 228 通过、3 跳过。最初沙箱不允许绑定本地端口造成 PermissionError，提升环境重跑后通过；未把该环境失败归因于产品。
- P1 分支的真实隔离 Sysbox/WireGuard flow 验证 2 项通过，329.59 秒；覆盖原有完整比赛以及新增完整暂停恢复/快速 A→B→A、旧凭据拒绝、同 generation/subnet 和资源清理。

最终组合版本 `1d6baca` 的 flow/access/observability/recovery **16 项全部通过**，804.15 秒（13 分 24 秒）。包括原有及新增切题流程、数据面重启恢复、跨队与放宽路由隔离、真实事件采集、组件重启、Loki 故障补发、观测引用隔离，以及离线备份恢复后继续开新比赛。后续改动仅为验收文档。

回收核对：本轮 E2E Compose 容器、动态赛题容器、网络、卷和临时 runner 均无残留；cfwg0 与测试选手命名空间已释放。其他实例原有命名空间未修改。临时单元测试 PostgreSQL 容器在验证完成后删除。

## 验证边界与运行约束

远端 Gitea repository runner 列表为空。新 PR 和修改前 main 的 Actions 都停在 waiting；主分支未配置 required status checks。本轮合并依据明确记录的本地独立审查与执行证据，没有声称远端 CI 通过，也没有关闭或绕过分支保护。CI 工作流已补齐新门禁，runner 恢复后可执行。

当前仍是单控制面；收敛与生命周期共用操作锁，慢销毁会增加写操作等待。外部 Apply 与诊断事件没有跨系统 exactly-once 承诺。新增迁移 005 只追加，回填历史 inactive 的待清理和撤销意图，历史成绩与事件不删除。

真实 E2E 使用仓库历史验收方案的一次性 root 工具容器（host network、NET_ADMIN/SYS_ADMIN、TUN 和共享 netns），只读挂载源码与 Python 环境，fixture 创建随机 E2E project 并自行清理。测试前确认专用 cfwg0 不存在；没有停止或修改已有生产实例。

原始日志位于本机 `/tmp/cyberfield-review-e2e-20261007` 和 `/tmp/cyberfield-review-final-e2e-20261007`，临时路径不等于长期证据归档。测试不包含新的 Firecracker VM 实机专项验收；浏览器清单测试不替代该验证。
