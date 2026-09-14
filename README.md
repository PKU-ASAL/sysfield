> 当前认证、架构和测试入口见 [架构](docs/architecture.md) 与 [运行指南](docs/operations.md)。旧用户 token 和 headless dsh driver 已退役。

# CyberField

CyberField 是**靶场编排层**：它决定「哪支队伍在哪道题上拥有哪个环境」，并保证这些环境在比赛时间窗内可用。

它不做计分、不做提交判定、不做榜单、不做选手门户——那些交给 CTFd 之类的现成平台，
通过 CyberField 的 API 对接。实例的真实状态由 [sysbox](https://github.com/PKU-ASAL/sysbox)
拥有，CyberField 只维护期望状态并收敛。

完整设计见 [`docs/architecture.md`](docs/architecture.md)。

## Quickstart

```bash
# 1. 准备配置（一份 .env 管全部服务）
cp .env.example .env   # 填 CYBERFIELD_MASTER_KEY、SYSBOX_POSTGRES_PASSWORD、DEEPSEEK_API_KEY

# 2. 一键拉起全部服务（sysbox 环境编排 + tetragon 观测 + cyberfield 平台）
./cyberfield up

# 3. 跑一次 L1 比赛
./cyberfield campaign up -f campaigns/l1.yaml   # 建赛+开赛+等 ready（打印 assignment_id）
./cyberfield dsh <assignment_id>                # dsh 攻击 + 提交 flag
```

> sysbox-agent 首次启动会自动注册身份并探测能力（有 docker.sock 就报 `docker`+`veth`，
> 无 `/dev/kvm`/libvirt 则自动剔除，结果见 `substrate.*` label；可用
> `SYSBOX_AGENT_SUBSTRATES` 显式声明）。identity 持久化到 `.sysbox/api`，
> 之后重启免重复，无需手动执行 `agent register`。

## 命令

统一入口 `./cyberfield`（CLI）；`make` 是它的薄别名，两者等价。

| 命令 | 作用 |
|---|---|
| `./cyberfield up [--service xxx]` | 起全套服务 / 只起单点（首次 build 镜像）|
| `./cyberfield down [--service xxx]` | 停全套 / 只停单点 |
| `./cyberfield clean` | 停全套 + 删数据卷（连同 DB）|
| `./cyberfield campaign {up,down,status,clean} -f xxx` | 读 yaml 建赛 / 归档 / 查状态 / 彻底删（多队多题）|
| `./cyberfield scenario {up,down,status,clean} -s xxx` | 建赛 / 归档 / 查状态 / 彻底删（单队单题，只收敛）|
| `./cyberfield dsh <assignment_id>` | dsh 容器拨号→攻击→提交 flag |
| `./cyberfield reset` | 彻底归零（清 DB + sysbox 全部 `cf-*` topology）|

`make` 别名：`make up [SERVICE=xxx]`、`make campaign [ACTION=up\|down\|status\|clean] [F=xxx]`、
`make scenario [ACTION=...] [S=xxx]`、`make dsh A=xxx`、`make reset`。

单点服务名（`--service` / `SERVICE=`）：`sysbox-api`、`sysbox-agent`、`sysbox-postgres`、
`tetragon`、`cyberfieldd`、`cyberfield-wg`、`cyberfield-obs`、`postgres`。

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

各字段与三个时间偏移的详解见 [`docs/campaign-definition.md`](docs/campaign-definition.md)。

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
平台代码（Go 服务 + 前端）：
  cmd/          Go 二进制入口：cyberfieldd（编排 + API）、cyberfield-gateway（观测网关）、
                cyberfield-obs（观测采集）、cyberfield-wg（wireguard 数据面）、
                process-exporter（进程导出）、sla-collector（SLA 采集）
  internal/     Go 库：core（内核，零 IO）/ app（用例编排）/ adapter（协议适配）
  migrations/   DB 迁移（只允许追加）
  web/          运维视图前端（React + Vite，自包含：源码 + Dockerfile + nginx.conf）

契约：
  api/          OpenAPI 契约（cyberfield.v1.yaml 对外 / sysbox.v1.yaml 消费 sysbox）

内容与工具：
  campaigns/    比赛资产（scenarios/ 赛题库 + *.yaml 比赛定义）
  scripts/      运维脚本（cyberfield.py CLI + lib/scenario/campaign/ctfd/cleanup）
                + 参赛者 driver（contestant/attack.py）

部署与文档：
  deploy/       部署编排：compose.yaml 总入口 + sysbox/ tetragon/ cyberfield/ ctfd/
                dsh/ dsh-web/
  docs/         架构与设计文档（分层判据见 architecture.md，比赛参数见 campaign-definition.md）
  tests/        架构约束、契约完备性、赛题脚本

  cyberfield    CLI 入口（sh wrapper → scripts/cyberfield.py）
```

Go 的 `cmd/` + `internal/` 必须在 module 根（import 路径 `github.com/pku-asal/cyberfield/internal/...`），
因此不采用 `apps/` 式前端 monorepo 分组——`web/` 作为唯一的非 Go 应用自包含在顶层。

