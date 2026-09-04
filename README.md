# CyberField

CyberField 是**靶场编排层**：它决定「哪支队伍在哪道题上拥有哪个环境」，并保证这些环境在比赛时间窗内可用。

它不做计分、不做提交判定、不做榜单、不做选手门户——那些交给 CTFd 之类的现成平台，
通过 CyberField 的 API 对接。实例的真实状态由 [sysbox](https://github.com/PKU-ASAL/sysbox)
拥有，CyberField 只维护期望状态并收敛。

完整设计见 [`docs/architecture.md`](docs/architecture.md)。

## 当前状态

重写进行中。旧架构（约 4 万行）已删除，可在 git 历史中查阅；`9fbb80e` 是删除前的最后一个提交。

已落地：

| | |
|---|---|
| `api/sysbox.v1.yaml` | CyberField 对 sysbox 的消费者契约，两仓库唯一的协同面 |
| `internal/core/campaign` | 零 IO 的收敛内核：`Decide` 纯函数、`Assignment` 模型、五态 campaign、孤儿检测、deadline 分层校验 |
| `tests/architecture` | 分层约束：`internal/core` 只许 import 标准库，且不得 import 任何队列 |

尚未落地：`internal/core/scenario`、`internal/core/canary`、`internal/app`、
`internal/adapter`、store 与迁移、HTTP、CLI、运维视图前端。

**本仓库当前没有可运行的服务。** 恢复运行依赖 sysbox 侧实现契约中标注
`x-cyberfield-status: pending` 的四项：`status.conditions[]`、`deadline_at`、
`check`/`assert`、`sensitive` 输入通道。

## 开发

```bash
go build ./...    # 编译
go test ./...     # Go 测试
make test-module  # 赛题节点内 Python 脚本的测试
```

## 仓库结构

```
api/            契约（人写）
internal/core/  零 IO 内核——不知道数据库、HTTP、sysbox 存在
assets/         示例赛题
tests/          架构约束、契约完备性、赛题脚本
docs/           architecture.md 是唯一的架构文档
```

三层划分的判据，每层一句话，各配一个架构测试：

| 层 | 一句话 | 可检验判据 |
|---|---|---|
| `core` | 不知道数据库、HTTP、sysbox 存在 | import 列表只有标准库 |
| `app` | 知道「要做什么」，不知道「怎么发出去」 | 只 import `core` 与 ports 接口 |
| `adapter` | 知道协议细节，不做决策 | 无决定业务结果的分支逻辑 |
