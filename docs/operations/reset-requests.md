# ResetRequest 持久重置

每次 HTTP reset 使用 `Idempotency-Key` 创建 `reset_requests`。同一 assignment/key
返回同一 request；只有实际执行成功才写入新 generation，失败保留 failure 和原 generation。
ResetRequest 与现有 durable journal 分工：它记录业务申请/结果，AssignmentRepository
仍负责撤销、generation、flag instance、subnet 和 lifecycle event 的原子执行。

当前请求执行仍由现有 reset use case 串行化；请求表先写 pending，再执行，完成后写
succeeded/failed。旧代日志、子网和 flag instance 不删除。迁移 012 只新增请求表，
不改旧 migration/checksum。

本阶段已验证请求幂等存储和定向 PostgreSQL 迁移。额度/冷却、adversarial 审批、
取消/恢复状态机和真实 Docker/VM reset 演练仍是后续收口项；未在生产或现有实例上执行。
