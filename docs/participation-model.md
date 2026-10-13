# 用户报名与内部队伍

CyberField 以用户为参赛主体。一个已批准的 OIDC 用户在一场 offensive Campaign 中对应一条内部 `campaign_teams` 记录。用户不创建、加入或管理队伍，也不选择红蓝席位；team ID 仅是 Match、Assignment、计分和 Agent 凭据沿用的内部稳定键。

## 账号准入

OIDC 首次登录创建 `pending` 用户。管理员在平台用户管理页批准或暂停 contestant，状态变更写入 `user_status_events`；role 与审批状态分离。管理员与本地 bootstrap 超级管理员默认 `approved`。浏览器会话每次读取当前数据库状态；暂停用户的会话、已签发的用户 Agent 凭据和报名均失效。

## Offensive 报名

用户在比赛大厅看到可报名及本人已加入的比赛。`POST /v1/campaigns/{campaign_id}/join` 只取当前 OIDC 用户，不接收 team ID、学号、收分队伍或席位。比赛须处于 `committed` 或 `open` 且未过结束时间。

服务端以 Campaign 容量锁串行化报名，在锁内复查审批状态和 `(campaign_id, member_user_id)` 绑定。已报名返回原内部队伍和环境数量；新报名原子创建内部 team、一个红席 Match、按赛题顺序排列的 Assignment、generation-zero flag 摘要和初始 `queued` 事件。现有部分唯一索引保证同一用户在同一 Campaign 只能绑定一支内部队伍。事务失败不会留下部分 Match 或环境。

`committed` 报名只持久化环境，不运行资源。`open` 后用户首次进入或重新选择比赛，按 Match 的 `max_active_environments` 激活前几个待启动环境；重复选择不延长已激活环境的就绪期限。后续切题使用既有 Assignment 激活流程。

## 两种模式与蓝方

Adversarial 仍由管理员在创建 Match 时一次确定红蓝席位和赛题，不能在定稿后增改席位。Offensive 蓝方使用可撤销的 Match 观察者授权；观察者及 Adversarial 蓝席只能读取或导出当前授权环境的观测。红方提交 flag、攻击接入和环境激活均按 Match 红席解析，不能以 `assignment.team_id` 作为授权事实。

## 兼容入口

旧 `/auth/oauth/join` 的比赛码路径委托同一用户报名事务。管理员队伍登记、CSV 导入和 team token 仍用于维护或尚未绑定用户的内部队伍；一旦队伍绑定 OIDC 用户，team-token 会话与 team 类型 Agent 凭据不能继续使用。普通用户界面不展示队伍 token、比赛码或组队操作。

CSV 重复导入只在队伍没有有效 token 时补发，不轮换已经分发的 token。token 原文只显示一次；若签发成功但响应丢失，管理员须通过该队伍的显式 token 轮换入口重新签发。

旧比赛历史不迁入本版本。`019_match_aggregate.sql` 要求空比赛数据库，具体升级及备份边界见[运维指南](operations.md)。已归档比赛的完整导出见[归档取证包](operations.md#已归档比赛取证包)。
