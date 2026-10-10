# 比赛模型与定义

Campaign 组织队伍、赛题 revision、时间窗、模式与 reset 策略。每个定稿 Match 关联一套 Assignment 环境和固定红蓝席位，队伍本身没有永久红/蓝角色。`offensive` 可选只读蓝席；`adversarial` 要求红蓝席位。蓝席当前可以查询/导出观测，没有环境防守写操作或 writeup 计分。

比赛经历 `draft → committed → open → closed → archived`：提交冻结配置，显式开赛才创建运行环境；归档保存成绩和历史，待资源清理完成才释放接入与拓扑。定稿席位不能改派或补入，不能从 Assignment 的命名 team 推断收分和访问权。

红席提交当前 generation 的 flag，同一 objective 跨代只计分一次。reset 会撤销旧接入和包、轮换 flag、保留成绩与历史观测，直到新环境 ready 才成功。`offensive` 仅红席可按额度自助申请；`adversarial` 的参与席位可申请，但须管理员审批。浏览器显示不代表权限，后端每次按席位和代次检查。

## Campaign YAML

`./cyberfield campaign up -f <file>` 发布引用的赛题、创建比赛和队伍、定稿 Match/Seat、显式开赛并等待 active 环境就绪。管理控制台可在页面上完成同一业务流程，不要求手填内部 ID。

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
| `mode` | 默认 `offensive`：红席必需、蓝席可选且只读。`adversarial` 要求每个 Match 有红蓝席位。 |
| `matches` | 引用本文件的队伍和赛题。`offensive` 省略时，为每队每题创建单红席 Match；`adversarial` 必填。席位定稿后不能修改或补入。 |
| `disclosure` | 题面披露档位：`low`、`mid`、`high`。 |
| `reset_max`、`reset_cooldown_seconds` | 选手重置额度和冷却；0 次禁用选手请求。对抗模式的请求需要管理员审批。 |
| `window_open_offset`、`window_close_offset` | 相对于执行建赛命令时刻的访问窗口；支持负数和 `s`/`m`/`h` 后缀。默认 `-1m` 与 `6h`。 |

窗口只定义时间边界；`committed` 不启动环境，显式开赛进入 `open` 后才开始收敛。关闭或归档后不再授予新接入，历史成绩与观测保留，资源由持久清理流程异步释放。详见[架构](architecture.md)与[运维指南](operations.md)。
