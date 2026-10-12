# 比赛模型与定义

Campaign 组织队伍、赛题 revision、时间窗、模式与 reset 策略。管理侧的 Match 聚合按题目顺序排列的 Assignment 环境：`offensive` 每支红队一个 Match，`adversarial` 每组固定红蓝配对一个 Match。同一队伍可以在不同对局中担任不同角色；蓝队当前只能查询/导出观测，没有防守写操作或 writeup 计分。

比赛经历 `draft → committed → open → closed → archived`：提交冻结比赛配置，开赛前可创建环境记录，但不会启动运行资源。Offensive 导入队伍时为其建立全部赛题的待激活环境；开赛后红队首次登录按赛题顺序激活最前面的环境，数量不超过该比赛的并行上限，后续按环境切换。Adversarial 管理员先确定固定红蓝配对及赛题集合，创建事务一次保存全部环境。归档保存成绩和历史，待资源清理完成才释放接入与拓扑。

每个 Assignment 通过环境归属指向唯一 Match。红蓝席位只挂在 Match 上，供计分、reset 和授权使用。Offensive 后续绑定的蓝队是独立、可撤销的只读观测授权，不修改固定席位。Adversarial 的蓝队与该 Match 内所有环境固定一致；同一红队同一道题只分配一次。不能从 Assignment 的命名 team 推断收分和访问权。

红席提交当前 generation 的 flag，同一 objective 跨代只计分一次。reset 会撤销旧接入和包、轮换 flag、保留成绩与历史观测，直到新环境 ready 才成功。`offensive` 仅红席可按额度自助申请；`adversarial` 的参与席位可申请，但须管理员审批。浏览器显示不代表权限，后端每次按席位和代次检查。

## Campaign YAML

`./cyberfield campaign up -f <file>` 发布赛题、创建比赛和队伍、配置 Match、显式开赛并等待环境就绪。联测脚本在开赛后使用刚签发的队伍 token 触发首次登录；管理员控制台不会代替选手登录。管理控制台可完成同一组织流程，不要求手填内部 ID。

```yaml
campaign_id: l123
name: L1 联测
mode: offensive
disclosure: low
reset_max: 1
reset_cooldown_seconds: 0
teams:
  - id: team-a
    name: Team A
  - id: team-b
    name: Team B
scenarios:
  - L1-struts2
matches:
  - scenario: L1-struts2
    red_team_id: team-a
    blue_team_id: team-b
window_open_offset: -1m
window_close_offset: 6h
```

| 字段 | 规则 |
|---|---|
| `campaign_id`、`teams[].id` | 此 CLI 文件必须显式提供合法的小写资源 ID；管理控制台可让服务端生成。显示名与 ID 分开。 |
| `teams`、`scenarios` | 至少一支队伍和一道赛题；短名映射在 `scripts/lib.py` 的 `SCENARIOS`。 |
| `mode` | 默认 `offensive`：每支导入队伍都是红队，蓝队是可撤销的只读观察者。`adversarial` 要求每个 Match 有固定红蓝配对。 |
| `matches` | `offensive` 可省略，此时每队自动取得全部赛题环境；填写时，同一红队必须为全部赛题指定同一观察蓝队。`adversarial` 必填：按红蓝配对合并所选赛题，同一红队赛题不得重复分配。 |
| `disclosure` | 题面披露档位：`low`、`mid`、`high`。 |
| `reset_max`、`reset_cooldown_seconds` | 选手重置额度和冷却；0 次禁用选手请求。对抗模式的请求需要管理员审批。 |
| `window_open_offset`、`window_close_offset` | 相对于执行建赛命令时刻的访问窗口；支持负数和 `s`/`m`/`h` 后缀。默认 `-1m` 与 `6h`。 |

窗口只定义时间边界；`committed` 不启动运行环境。Offensive 还需红队在 `open` 状态首次登录，才开始收敛题目；`max_active_per_team` 默认 1，激活新题目时仅在并行席位已满后暂停旧环境。关闭或归档后不再授予新接入，历史成绩与观测保留，资源由持久清理流程异步释放。详见[架构](architecture.md)与[运维指南](operations.md)。
