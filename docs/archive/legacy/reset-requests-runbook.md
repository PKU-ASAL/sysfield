# 持久 ResetRequest 与恢复

## 请求与审批

建赛配置 `reset_max`（0–10000）和 `reset_cooldown_seconds`（0–31536000）在 committed
后冻结。0 次禁用选手申请；额度按 Assignment 的已开始执行次数计算，失败也占用一次；
冷却从 started_at 计算。拒绝审批不消耗额度。管理员直接请求可绕过选手额度，但不能绕过
比赛窗口、资源所有权或清理屏障。

- POST `/v1/assignments/{id}/reset`：浏览器 session + CSRF；必填 Idempotency-Key
  和 JSON reason。offensive 仅红队可自助；adversarial 双方均进入 awaiting_approval。
- GET `/v1/assignments/{id}/reset-requests`：本 Match 参与者或管理员，最新 100 条。
- GET `/v1/reset-requests/{id}`：读取持久状态。
- POST `/v1/reset-requests/{id}/approve` 或 `/reject`：管理员决定。

相同键、主体、reason 返回原记录，即使额度已用完；改变请求体或主体返回冲突。
同一 Assignment 只能有一个进行中请求。API token 不得申请/审批；不能把普通用户
伪装的 Role 字段当管理员，数据库重新检查 users.role 与 OAuth membership。
选手任务页可提交原因和查询状态，管理环境详情页可发现待审请求、批准/拒绝并跟踪执行。

## 恢复状态

`awaiting_approval → pending → running → rebuilding → succeeded/failed`；拒绝为 rejected。
202 仅表示请求已保存。成功必须等待新代 Assignment ready，不以代次提交代替环境完成。

pending 开始时，在同一事务记录 started_at、active=false/suspend_pending、业务 revision、
旧接入撤销与 package 失效。实例重启不会清除此 fence。原有 reconciler/durable journal
负责受理不明 Apply 的恢复、失败 Apply ownership handoff、确认销毁和空库存、删除元数据。
reset worker 继续执行已撤销 peer 的注销；确认后才允许进入下一阶段。

切代事务要求准确的 suspend revision 成功记录、无未完成 journal、无未确认 peer；
一次提交 generation、flag_instances、历史目录、请求 rebuilding checkpoint 和事件。
事务失败整体回滚，恢复重试不再推进一次代次；若新环境失败不恢复旧 flag。
审批期间关窗终结请求；执行期间关窗保留原有清理 ownership，由既有生命周期完成清理。

所有 worker 操作有界。每次外部操作前持久化 last_attempt_at，使失败撤销或协调等待
不会永远占据批次前 64 条；未真正尝试的请求在下一轮优先处理。
没有同步 Reset 的运行时旁路。

## 历史与切换

assignment_generations 保存可信代次起止与 reset request 引用。初始创建、自动 rebuild
和 reset 均登记；不使用从 0 到 current 的数字范围伪造历史。reset 不删除 award、
flag_instances、observation references 或 canonical archive。当前代 flag 提交规则不变。
迁移 014 会拒绝不完整的历史 reset_requests，不会擅自重放或删除现场。
对应的阶段性验收与边界见[历史证据](../evidence/2026-10-10-reset-approval-recovery.json)。
