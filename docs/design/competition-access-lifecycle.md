# 比赛准入与资源生命周期

## 比赛码

比赛码与 campaign 绑定，创建后持续有效。重复读取和生成请求复用现有码；只有明确调用 reset 才替换。一个比赛码可以被多支队伍使用，但加入仍受比赛状态、时间窗口和队伍上限限制。

明文比赛码只在管理员接口显示；数据库保存 hash 和加密副本。比赛码不是 API 身份，也不直接授予环境访问权限。

## 队伍加入

管理员为队伍生成可复用、可轮换的 `cf_team_` 登录 token。选手每次提交 token，服务端都会创建新的队伍 session；旧 token 在轮换或撤销后立即失效。队伍 session 受比赛截止时间和比赛状态约束。

## 环境接入

assignment 必须达到 `ready`，且比赛处于有效窗口，才允许 provision 和下载接入包。接入包包含：

- `wg0.conf`；
- 当前披露级别的 `AGENTS.md`；
- WireGuard skill 和 Flag 提交 skill；
- 可选的完整 ZIP。

Agent 凭据在赛题页面单独创建，绑定 assignment 和当前 generation。浏览器提交使用 session；Agent 提交使用 opaque API token。两者都经过同一资源授权和计分用例。

WireGuard lease 保存 `expires_at` 和数据面删除状态。比赛窗口结束、assignment 归档或管理员撤销时，控制面撤销全部 peer；删除失败的 peer 在后台重试，直到 `deregistered_at` 完成。重复 grant 产生的多个 peer 会全部回收。

管理员还可以单独撤销某支队伍的全部登录 session。轮换队伍登录 token 只阻止未来登录，不影响已经建立的 session；“撤销全部 session”是立即踢出队伍的显式操作。

## 归档

到期归档和手动归档都进入同一生命周期服务。归档保留比赛、队伍、成绩、事件和历史 assignment；reconcile 异步释放全部 topology generation、Sysbox workspace、WireGuard lease、接入包和 subnet。

比赛只有在所有 assignment 的 `assignment_cleanup` 为 `complete` 时，才显示“资源已清理”。清理失败会保留 pending 状态并重试，不直接删除状态记录。
