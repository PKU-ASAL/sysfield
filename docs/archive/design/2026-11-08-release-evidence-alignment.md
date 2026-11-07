# 释放证据与双仓库对齐

本次设计承接已确认的职责边界：Sysbox 提供运行身份对应的底层事实，控制面持久化业务意图并核验完成条件。cyberfield 保留原目录、模块、服务名及持久身份，相关生命周期行为与 sysfield 对齐。

## 契约

- 普通拓扑查询不授权资源释放。新增窄端口 `ReleaseAbsenceObserver.ObserveReleaseAbsence(context.Context, string) (bool, error)`。
- 只有成功、身份匹配、字段完整且没有 workspace/state/active run/placement 的明确 `gone` 回答才能确认目录缺失。普通 404、错误身份、矛盾和无法读取的证据阻断结清。
- 目录证明依赖已配置的受信任 Sysbox 与完整持久状态，不声称扫描了任意宿主残留。消费者不另建底层库存。
- 归档、暂停和恢复扫描共用判据；先落本次意图。空远端引用仅表示没有记录回执，不表示从未受理。
- 已记录远端引用的失败操作保留人工恢复边界。Apply/rebuild 不通过缺失捷径结清。
- 终态证据检查覆盖每个世代；相反证据不能作为普通成功 reason 提交。未收敛归档也不能绕过检查。
- 每次暂停保留当前 generation/revision 的完成行，以满足 reset 的事务检查。成功意图不等于执行过新的远端 Destroy。

## 实施与验证

1. sysfield：先增加失败回归，再修复 `services/match/internal/app/reconcile`、`adapter/sysbox`、`adapter/postgres/runtime_operations.go` 及消费者契约。
2. cyberfield：先验证当前直接跳过丢失本次 journal 的回归，再映射参考实现至 `internal/` 和 `api/`；保留已有兼容适配。
3. 统一最新业务意图排序与 fake 行为，验证 PostgreSQL CAS、已受理失败守卫，以及 reset 对精确暂停 revision 的要求。
4. 运行聚焦测试、相关 Go 套件与 race；数据库使用本次创建的一次性实例，不读取部署数据库。
5. 增加不依赖解题的生命周期验收，覆盖从未激活归档、切换后归档、快速切换、reset 与证据收尾。真实数据面由用户在已确认的隔离运行窗口串行执行，记录实际结果。
6. 独立 agent 审查两边工作区变更与归一化差异。只记录实测成功，不将跳过或未执行记为通过。

## 范围

不调整比赛计分或赛题内容，不重写已发布迁移，不清除失败 journal，不改运行实例。本次修复不提供已发生故障的自动数据修复，也不引入新的 Sysbox 服务端协议。
