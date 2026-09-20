# 架构收敛记录

当前代码已经完成以下收敛：

- 浏览器统一使用 UAAA OIDC、HttpOnly session 和 CSRF；旧密码与永久用户 token 已删除。
- API、gateway 和 Agent 使用统一 Principal、scope、资源范围和当前成员关系检查。
- Agent 使用 assignment 范围 opaque token；队伍加入 token 只建立队伍 session。
- 比赛计分由 CyberField 内部 scoring 模块负责，提交和网页／Agent 共享同一用例。
- 接入包的 provision 与只读下载分离，包含 `AGENTS.md`、WireGuard 配置和提交说明。
- 自动归档和手动归档复用同一生命周期服务；资源清理有独立的 `assignment_cleanup` 状态。
- PostgreSQL 保存业务状态和事件；Prometheus 保存指标；Loki 保存运行日志。
- dsh 提供共享镜像的 `web`（人在环交互式）与 `headless`（`dsh --profile headless`）两个 target；headless 由仓库 E2E harness（`tests/e2e/harness/contestants/dsh.py`）驱动。

当前控制面按单实例运行，进程内操作锁不提供多副本协调能力。若以后部署多个 API 副本，需要把 provision、reset、activate 和 archive cleanup 的协调升级为数据库租约或分布式工作流。

历史设计和迁移记录只用于追溯，不是当前实现契约。当前契约以 `docs/architecture.md`、`docs/operations.md`、OpenAPI 文件和测试为准。
