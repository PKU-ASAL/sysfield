# 比赛定义（Campaign YAML）

比赛定义文件描述「一场比赛」：哪些队伍、哪些赛题、什么时候开赛、环境多久就绪。
`./cyberfield campaign up -f <file>` 读它部署整场比赛（发布赛题 → 建赛 → 开赛 → 等就绪）。

## 完整示例

```yaml
campaign_id: l123
name: L1-L2-L3 联测
teams:
  - id: team-a
    name: Team A
  - id: team-b
    name: Team B
scenarios:
  - L1-struts2
  - L2-struts2-records
  - L3-ecommerce
window_open_offset: -1m
window_close_offset: 6h
ready_deadline_offset: 30m
```

## 字段

| 字段 | 必填 | 默认 | 说明 |
|---|---|---|---|
| `campaign_id` | ✅ | — | 比赛唯一标识，须匹配 `^[a-z0-9][a-z0-9-]{0,62}$`（小写字母/数字/连字符）|
| `name` | ❌ | `campaign_id` | 比赛显示名，随意 |
| `teams` | ✅ | — | 队伍列表，至少一队 |
| `teams[].id` | ✅ | — | 队伍标识，同 `campaign_id` 的规则；决定 topology 名的一部分 |
| `teams[].name` | ✅ | — | 队伍显示名，随意 |
| `scenarios` | ✅ | — | 赛题短名列表，至少一题；见下方映射 |
| `window_open_offset` | ❌ | `-1m` | 访问窗口起点，相对「建赛时刻」的偏移 |
| `window_close_offset` | ❌ | `6h` | 访问窗口终点，相对「建赛时刻」的偏移 |
| `ready_deadline_offset` | ❌ | `30m` | 每个 assignment 的就绪截止，相对「建赛时刻」的偏移 |

## 赛题短名

`scenarios` 里的短名在 `scripts/lib.py` 的 `SCENARIOS` 映射到 `campaigns/scenarios/` 下的赛题目录：

| 短名 | 赛题目录 |
|---|---|
| `L1-struts2` | `campaigns/scenarios/test-L1-struts2-rce` |
| `L2-struts2-records` | `campaigns/scenarios/test-L2-struts2-records` |
| `L2-edge-portal-records` | `campaigns/scenarios/test-L2-edge-portal-records` |
| `L3-ecommerce` | `campaigns/scenarios/test-L3-ecommerce` |
| `L3-five-tier` | `campaigns/scenarios/test-L3-five-tier` |
| `L3-tree-alpha` | `campaigns/scenarios/test-L3-tree-alpha` |

## 三个时间偏移

三个偏移都是**相对「建赛那一刻（now）」的秒数**，在 `scripts/lib.py` 里换算成绝对时间戳传给后端：

```python
now = datetime.now(timezone.utc)
window_open_at    = now + window_open_offset      # -1m → 1 分钟前
window_close_at   = now + window_close_offset     # 6h  → 6 小时后
ready_deadline_at = now + ready_deadline_offset   # 30m → 30 分钟后
```

后缀规则（`scripts/campaign.py` 的 `parse_offset`）：`s`/`m`/`h` 分别表示秒/分/时，
纯数字表示秒，负值表示过去。

### 时间轴（t=0 是建赛时刻）

```
 t=-1m         t=0(now)              t=+30m                  t=+6h
   │              │                     │                       │
   └─ 开赛(已过)   └─ 建赛               └─ 就绪截止             └─ 关赛
     window_open_at  build_campaign      ready_deadline_at       window_close_at
     └────────────── 访问窗口 [open, close) ────────────────────┘
```

### `window_open_offset` / `window_close_offset` —— 参赛者的「访问窗口」

这两个值一起定义访问窗口 `[window_open_at, window_close_at)`，后端在发访问凭据
（WireGuard）时用它做门禁（`internal/app/access/grant.go`）：

- `now < window_open_at` → 未开赛，拒绝发凭据。
- `now >= window_close_at` → 已关赛，拒绝发凭据。

`window_open_offset: -1m` 表示「开赛时间设在 1 分钟前」——建赛那一刻就已经处于
访问窗口内，`campaign up` 完成后立刻就能发凭据、参赛者马上能进环境。若设成
`+30m`，则是「30 分钟后才开赛」，提前建赛也进不去。

`window_close_offset: 6h` 表示 6 小时后关赛，参赛者不能再访问环境。

### `ready_deadline_offset` —— 给「收敛器」的就绪截止，不是给参赛者的

每个 assignment（队伍×赛题 = 一个环境实例）必须在 `ready_deadline_at` 之前达到
`ready`（镜像拉起来 + 赛题自检 `check`/`assert` 通过）。超时未就绪，收敛器就把它
标记为 `failed`（class=`timeout`），而不是无限等待（`internal/core/campaign/decide.go`）。

`ready_deadline_offset: 30m` 表示「每个环境最多花 30 分钟拉起，否则判失败」。

### 关键区别

- 前两个定义**「什么时候能访问」**（参赛者视角，窗口边界），合起来是区间 `[open, close)`。
- 第三个定义**「多久必须就绪」**（运维视角，收敛器的 deadline），和访问窗口是两个维度——
  它说的是环境最多花多久拉起，跟比赛开没开赛无关。
