# 比赛运行说明

本文以 `offensive` 为主要赛制，说明管理员如何组织一场多队、多题比赛。平台将每支红队在本场比赛中的全部赛题环境聚合为一个 Match；每道题仍有独立的 Assignment，环境的启动、停止、重置和日志导出都以 Assignment 为操作对象。

## Offensive 流程

### 1. 准备赛题

管理员先导入包含 `sysbox/` 子目录的赛题 bundle。发布后，赛题 revision 不可变；比赛只引用已发布的 revision，不直接引用本地目录。

```sh
./cyberfield scenario import --dir ./my-scenario
```

### 2. 创建比赛

比赛配置包括名称、模式、时间窗、并行环境上限和重置策略。`offensive` 是默认模式；每支导入队伍都是红队。

```yaml
campaign_id: l1-offensive
name: L1 联调
mode: offensive
disclosure: low
reset_max: 1
reset_cooldown_seconds: 0
scenarios:
  - L1-struts2
  - L1-web
teams:
  - id: red-alpha
    name: Alpha
  - id: red-beta
    name: Beta
window_open_offset: -1m
window_close_offset: 72h
```

CLI 会发布赛题、创建比赛并登记队伍：

```sh
./cyberfield campaign up -f campaigns/my-offensive.yaml
```

管理控制台也可以分别完成这些步骤。队伍 ID 是平台内部标识，不要求使用学号；队伍凭证由管理员发放。

### 3. Match 与环境

登记一支红队时，平台在一个事务中创建：

- 一个属于该红队的 Match；
- 一个固定的红席；
- 按比赛赛题顺序排列的 Assignment 环境；
- 每个 Assignment 当前 generation 所需的 flag 摘要和观测归属。

`committed` 只表示比赛配置已冻结，不启动运行资源。比赛进入 `open` 后，红队首次登录才会激活环境：平台从赛题顺序的前面开始，激活数量不超过 `max_active_per_team`，默认并行上限为 1。红队切换到另一道题时，平台在席位已满时暂停旧环境，再准备目标环境。

因此，“加入队伍”不是参赛步骤，管理员也不需要为每一道题单独新建对局。一个 Match 的题目清单在队伍登记或配对创建时确定；具体环境操作仍在环境页完成。

### 4. 参赛者与管理员职责

红队首次登录后才会触发环境激活和收敛。红席可以：

- 获取本队当前环境的攻击接入；
- 提交当前 generation 的 flag；
- 在策略允许时申请重置。

管理员可以在比赛工作区查看所有 Match 和 Assignment，并对具体环境执行启动、停止、重置和状态检查。重置会撤销旧接入、轮换 flag、保留成绩与历史观测，只有新环境重新就绪才算完成。

蓝队不是 Offensive 的固定席位。管理员可以在 Match 级绑定或撤销一个蓝队观察者；蓝队只能读取和导出该 Match 内环境的观测，不能提交 flag、修改环境或取得红队攻击包。

### 5. 关赛与清理

关闭或归档比赛后，不再授予新的接入。平台保留成绩、事件和观测归档，并异步清理运行资源。只有所有 Assignment 的 `assignment_cleanup=complete` 后，才认为环境、接入和拓扑已经释放。

```sh
./cyberfield campaign down -f campaigns/my-offensive.yaml
```

`down`/归档不会删除比赛记录。需要重新开始一场全新的联测时，应使用新的比赛 ID；开发或验收实例可以按实例级流程清空数据库、Sysbox 状态和观测消费者状态后重新初始化。

## Adversarial 简述

`adversarial` 由管理员在 Match 页面明确创建固定的红蓝配对，并一次选择该 Match 的赛题集合。一个 Match 仍聚合多道题和多个 Assignment，但其红席和蓝席在创建后固定，不能事后替换、追加或把同一道题分配给同一红队的另一配对。

蓝席拥有该 Match 全部环境的只读观测权限；重置请求需要管理员审批。不同蓝队配对会生成不同的 Match 和观测租户，不能互相查询或导出数据。

```yaml
mode: adversarial
scenarios:
  - L1-struts2
  - L1-web
teams:
  - id: red-alpha
    name: Alpha
  - id: blue-one
    name: Blue One
matches:
  - scenario: L1-struts2
    red_team_id: red-alpha
    blue_team_id: blue-one
  - scenario: L1-web
    red_team_id: red-alpha
    blue_team_id: blue-one
```

Adversarial 适合需要明确红蓝对手的比赛；如果只需要红队攻击和可选观测蓝队，使用 `offensive`，由管理员在 Match 级按需绑定观察者即可。

## 相关文档

- [比赛模型](competition.md)：Campaign、Match、Assignment、席位和权限不变式。
- [架构设计](architecture.md)：生命周期、资源执行、观测归档和授权边界。
- [运维指南](operations.md)：部署、清理、日志查询、导出和恢复。
- [赛题指南](scenarios.md)：bundle 结构、导入和 revision 发布。
