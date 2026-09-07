# CyberField

CyberField 是**靶场编排层**：它决定「哪支队伍在哪道题上拥有哪个环境」，并保证这些环境在比赛时间窗内可用。

它不做计分、不做提交判定、不做榜单、不做选手门户——那些交给 CTFd 之类的现成平台，
通过 CyberField 的 API 对接。实例的真实状态由 [sysbox](https://github.com/PKU-ASAL/sysbox)
拥有，CyberField 只维护期望状态并收敛。

完整设计见 [`docs/architecture.md`](docs/architecture.md)。

## Quickstart（从零跑通一次 L1 比赛）

前置：

- **sysbox**（环境编排，已 release v0.3.0）——宿主机部署，compose 已固化在本仓库 `deploy/sysbox/`（无需 clone sysbox 源码）：

  ```bash
  cp deploy/sysbox/.env.example deploy/sysbox/.env   # 改 SYSBOX_POSTGRES_PASSWORD
  docker compose --env-file deploy/sysbox/.env -f deploy/sysbox/compose.yml up -d   # API + Postgres（拉 v0.3.0 镜像）
  curl http://127.0.0.1:9876/v1/health   # {"status":"ok"}
  ```

  首次部署再注册 agent 身份并起 agent（identity 持久化到 `.sysbox/api`，之后重启免重复）：

  ```bash
  docker compose --env-file deploy/sysbox/.env -f deploy/sysbox/compose.yml -f deploy/sysbox/compose.agent.yml \
    run --rm --no-deps --entrypoint sysbox sysbox-agent agent register \
      --api http://sysbox-api:9876 --token "" --id local-docker --name local-docker \
      --capabilities docker,network --identity /var/lib/sysbox/agent/identity.json
  docker compose --env-file deploy/sysbox/.env -f deploy/sysbox/compose.yml -f deploy/sysbox/compose.agent.yml \
    up -d sysbox-agent
  ```

- **tetragon**（观测采集器，宿主机 eBPF）——compose 已固化在 `deploy/tetragon/`：

  ```bash
  docker compose -f deploy/tetragon/docker-compose.yaml up -d
  ```

- **DEEPSEEK_API_KEY**（仓库根 `.env` 里，或环境变量）。

```bash
# 1. 起平台（cyberfieldd + postgres + wireguard + obsrouter 观测路由）
make up

# 2. 建一场比赛（campaigns/l1.yaml：2 队 × 1 题 L1）
#    campaign.example.yaml 是「多队 × 多题」完整示例
make campaign-up F=campaigns/l1.yaml
# 收敛 ready 后打印每个 assignment_id

# 3. 用 dsh 打 team-a（grantAccess → wg 拨号 → dsh 攻击 → verify-flag 提交）
make dsh A=assign-e1a7eb421d848928
# 输出 [1/5]…[5/5]，最后 verify-flag 返回 { valid: true, team_id: team-a }

# 4. 看三类落盘数据（观测事件 / 比赛日志 / dsh session）
find .cyberfield -type f
```

## Makefile 命令

变量：`S`（赛题短名，默认 `L1-struts2`）、`F`（比赛定义 yaml，默认 `campaigns/campaign.example.yaml`）、
`A`（dsh 的 assignment_id）、`DSH_MODEL`（默认 `deepseek-v4-pro`）。

### 服务生命周期

| 命令 | 作用 |
|---|---|
| `make up` | 构建镜像并起 cyberfieldd + postgres + cyberfield-wg + obsrouter |
| `make down` | 停服务，保留数据卷 |
| `make clean` | 停服务并删数据卷（连同 DB） |

### 赛题（单队单题，只收敛不攻击）

| 命令 | 作用 |
|---|---|
| `make scenario-up S=L1-struts2` | 发布 → 建赛（team-a × 该题）→ 开赛 → 等 ready |
| `make scenario-down S=...` | 归档（收敛器 destroy + 删 sysbox 元数据）|
| `make scenario-clean S=...` | 归档 + 删 sysbox 元数据 + 删 DB 记录 |

### 比赛（多队 × 多题，读 yaml）

| 命令 | 作用 |
|---|---|
| `make campaign-up F=campaigns/l1.yaml` | 读 yaml → 发布全部赛题 → 建赛 → 开赛 → 等 ready |
| `make campaign-down F=...` | 归档 |
| `make campaign-clean F=...` | 归档 + 删 sysbox 元数据 + 删 DB 记录 |

### 参赛者 dsh

| 命令 | 作用 |
|---|---|
| `make dsh A=<assignment_id>` | dsh 容器拿 wg → 拨号 → 攻击 → 提交 flag（自动从 `.env` 读 key）|

### 彻底归零

| 命令 | 作用 |
|---|---|
| `make reset-all` | 清空 DB 全部业务数据 + sysbox 全部 `cf-*` topology |

### 测试

```bash
go build ./...    # 编译
go test ./...     # Go 单元测试 + 架构约束测试
make test-module  # 赛题节点内 Python 脚本测试
```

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
│   ├── observations/<topology>/events.jsonl   # obsrouter 采集的赛题节点 syscall 事件
│   └── logs/campaign.log                       # 比赛生命周期日志（up/down/clean）
└── agents/dsh/<assignment_id>/
    ├── home/                                   # dsh session（JSONL 推理留痕）
    └── workspace/                              # agent 工作目录
```

观测链路：宿主机 Tetragon → `cyberfield-obsrouter`（compose 常驻服务）按 `sysbox.topology`
label 路由 → `observations/<topology>/events.jsonl`。当前覆盖 docker 节点；VM/firecracker
节点需 guest 内采集，见 [`docs/design/observability-sensor.md`](docs/design/observability-sensor.md)。

## 仓库结构

```
cmd/            二进制入口（cyberfieldd、cyberfield-wg、cyberfield-obsrouter）
internal/       Go 代码：core（内核）/ app（端口）/ adapter（协议）
api/            契约（cyberfield.v1.yaml 对外、sysbox.v1.yaml 消费 sysbox）
migrations/     DB 迁移
campaigns/      比赛资产（scenarios/ 赛题库 + *.yaml 比赛定义）
scripts/        运维脚本（lib/scenario/campaign/cleanup）+ 参赛者 driver（contestant/attack.py）
deploy/         部署：cyberfield/（平台 compose+Dockerfile）、dsh/（参赛者容器）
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
