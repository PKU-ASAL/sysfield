# CyberField

CyberField 是**靶场编排层**：它决定「哪支队伍在哪道题上拥有哪个环境」，并保证这些环境在比赛时间窗内可用。

它不做计分、不做提交判定、不做榜单、不做选手门户——那些交给 CTFd 之类的现成平台，
通过 CyberField 的 API 对接。实例的真实状态由 [sysbox](https://github.com/PKU-ASAL/sysbox)
拥有，CyberField 只维护期望状态并收敛。

完整设计见 [`docs/architecture.md`](docs/architecture.md)。

## 当前状态

已落地并端到端跑通：

- 收敛内核 `internal/core/campaign`：`Decide` 纯函数、五态 campaign、孤儿检测、deadline 分层。
- 三层 `internal/app`（publish/build/open/archive/access/reset/reconcile）+ `internal/adapter`（sysbox HTTP / postgres / wireguard / httpapi）。
- 赛题 `campaigns/scenarios/`（L1/L2/L3：struts2 / edge-portal / ecommerce），含 flaglization 约定 + firewall 分段。
- 观测 `cmd/cyberfield-obsrouter`（host 单 Tetragon + sysbox.topology label 路由）。
- 参赛者 driver `scripts/contestant/`（grantAccess → wg 拨号 → dsh 攻击 → verify-flag），dsh 走 SDK 捆绑 runtime。

## 开发与运维

```bash
go build ./...    # 编译
go test ./...     # Go 测试
make test-module  # 赛题节点内 Python 脚本的测试

make up / down / clean                    # 起/停 cyberfieldd+postgres+wg
make scenario-up S=L1-struts2             # 发布+建赛+开赛+等 ready（单队单题）
make scenario-down / scenario-clean S=... # 归档 / 彻底删
make campaign-up F=campaigns/campaign.example.yaml  # 读 yaml 部署多队多题
make reset-all                            # 彻底归零（清 DB + sysbox 全部 cf-* topology）
```

## 仓库结构

```
cmd/            二进制入口（cyberfieldd、cyberfield-wg、cyberfield-obsrouter）
internal/       Go 代码：core（内核）/ app（端口）/ adapter（协议）
api/            契约（cyberfield.v1.yaml 对外、sysbox.v1.yaml 消费 sysbox）
migrations/     DB 迁移
campaigns/      赛题 + 比赛定义（scenarios/ 赛题库 + *.yaml 比赛定义）
scripts/        运维脚本 + 参赛者 driver
deploy/         部署：cyberfield/（平台 compose+Dockerfile）、dsh/（参赛者容器）
docs/           架构与设计文档
tests/          架构约束、契约完备性、赛题脚本
```

三层划分的判据，每层一句话，各配一个架构测试：

| 层 | 一句话 | 可检验判据 |
|---|---|---|
| `core` | 不知道数据库、HTTP、sysbox 存在 | import 列表只有标准库 |
| `app` | 知道「要做什么」，不知道「怎么发出去」 | 只 import `core` 与 ports 接口 |
| `adapter` | 知道协议细节，不做决策 | 无决定业务结果的分支逻辑 |
