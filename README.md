# CyberField

CyberField 是**靶场编排层**：它决定「哪支队伍在哪道题上拥有哪个环境」，并保证这些环境在比赛时间窗内可用。

它不做计分、不做提交判定、不做榜单、不做选手门户——那些交给 CTFd 之类的现成平台，
通过 CyberField 的 API 对接。实例的真实状态由 [sysbox](https://github.com/PKU-ASAL/sysbox)
拥有，CyberField 只维护期望状态并收敛。

完整设计见 [`docs/architecture.md`](docs/architecture.md)。

## Quickstart

```bash
# 1. 准备配置（各一份）
cp deploy/sysbox/.env.example deploy/sysbox/.env   # 改 SYSBOX_POSTGRES_PASSWORD
cp .env.example .env                                # 填 CYBERFIELD_MASTER_KEY、DEEPSEEK_API_KEY

# 2. 一键拉起全部服务（sysbox 环境编排 + tetragon 观测 + cyberfield 平台）
make up

# 3. 跑一次 L1 比赛
make campaign F=campaigns/l1.yaml      # 建赛+开赛+等 ready（打印 assignment_id）
make dsh A=<assignment_id>             # dsh 攻击 + 提交 flag
```

> **首次部署 sysbox**：`make up` 后还需注册一次 agent 身份（identity 持久化到
> `.sysbox/api`，之后重启免重复）：
>
> ```bash
> docker compose --env-file deploy/sysbox/.env \
>   -f deploy/sysbox/compose.yml -f deploy/sysbox/compose.agent.yml \
>   run --rm --no-deps --entrypoint sysbox sysbox-agent agent register \
>   --api http://sysbox-api:39876 --token "" --id local-docker --name local-docker \
>   --capabilities docker,network --identity /var/lib/sysbox/agent/identity.json
> docker compose --env-file deploy/sysbox/.env \
>   -f deploy/sysbox/compose.yml -f deploy/sysbox/compose.agent.yml up -d sysbox-agent
> ```

## 命令

统一「命名空间 + 变量」形式，`ACTION` 默认 `up`。

| 命令 | 作用 |
|---|---|
| `make up [SERVICE=xxx]` | 起全套服务 / 只起单点（首次 build 镜像）|
| `make down [SERVICE=xxx]` | 停全套 / 只停单点 |
| `make clean` | 停全套 + 删数据卷（连同 DB）|
| `make campaign [ACTION=up\|down\|clean] [F=xxx]` | 读 yaml 建赛 / 归档 / 彻底删（多队多题）|
| `make scenario [ACTION=up\|down\|clean] [S=xxx]` | 建赛 / 归档 / 彻底删（单队单题，只收敛）|
| `make dsh A=xxx` | dsh 容器拨号→攻击→提交 flag |
| `make reset` | 彻底归零（清 DB + sysbox 全部 `cf-*` topology）|
| `make test` / `make test-module` | Go 测试 / 赛题 Python 脚本测试 |

单点服务名（`SERVICE=`）：`sysbox-api`、`sysbox-agent`、`sysbox-postgres`、`tetragon`、
`cyberfieldd`、`cyberfield-wg`、`cyberfield-obs`、`postgres`。

## 比赛定义（YAML）

`campaigns/*.yaml` 定义一场比赛；赛题短名见 `scripts/lib.py` 的 `SCENARIOS` 映射
（`L1-struts2` / `L2-struts2-records` / `L2-edge-portal-records` / `L3-ecommerce`）。

```yaml
campaign_id: l1                 # 唯一标识，须 ^[a-z0-9][a-z0-9-]{0,62}$
name: L1 struts2 联测
teams:
  - id: team-a
    name: Team A
  - id: team-b
    name: Team B
scenarios:
  - L1-struts2
window_open_offset: -1m          # 相对「现在」的开赛偏移（s/m/h 后缀）
window_close_offset: 6h
ready_deadline_offset: 30m       # 每个 assignment 的就绪截止
```

## 运行时数据（`.cyberfield/`）

运行产生的三类数据统一落到可配置的数据根 `CYBERFIELD_DATA_DIR`（默认 `.cyberfield/`），
整个目录可挂 S3/juicefs：

```
.cyberfield/
├── campaigns/<campaign_id>/
│   ├── observations/<topology>/events.jsonl   # cyberfield-obs 采集的赛题节点 syscall 事件
│   └── logs/campaign.log                       # 比赛生命周期日志
└── agents/dsh/<assignment_id>/
    ├── home/                                   # dsh session（JSONL 推理留痕）
    └── workspace/                              # agent 工作目录
```

观测链路：宿主机 Tetragon → `cyberfield-obs`（compose 常驻服务）按 `sysbox.topology`
label 路由 → `observations/<topology>/events.jsonl`。当前覆盖 docker 节点；VM/firecracker
节点需 guest 内采集，见 [`docs/design/observability-sensor.md`](docs/design/observability-sensor.md)。

## 仓库结构

```
cmd/            二进制入口（cyberfieldd、cyberfield-wg、cyberfield-obs）
internal/       Go 代码：core（内核）/ app（端口）/ adapter（协议）
api/            契约（cyberfield.v1.yaml 对外、sysbox.v1.yaml 消费 sysbox）
migrations/     DB 迁移
campaigns/      比赛资产（scenarios/ 赛题库 + *.yaml 比赛定义）
scripts/        运维脚本（lib/scenario/campaign/cleanup）+ 参赛者 driver（contestant/attack.py）
deploy/         部署：compose.yaml 总入口 + sysbox/ tetragon/ cyberfield/ dsh/
docs/           架构与设计文档
tests/          架构约束、契约完备性、赛题脚本
```

## 架构分层

三层划分的判据，每层一句话，各配一个架构测试：

| 层 | 一句话 | 可检验判据 |
|---|---|---|
| `core` | 不知道数据库、HTTP、sysbox 存在 | import 列表只有标准库 |
| `app` | 知道「要做什么」，不知道「怎么发出去」 | 只 import `core` 与 ports 接口 |
| `adapter` | 知道协议细节，不做决策 | 无决定业务结果的分支逻辑 |
