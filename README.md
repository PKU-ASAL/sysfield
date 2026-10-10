# CyberField

部署配置与实例参数见 [deploy/README.md](deploy/README.md)，运行数据更新见 [状态迁移与恢复](docs/operations/state-and-recovery.md)。旧安装必须先预检路径，不能直接用新默认目录替换旧数据挂载。

CyberField 是比赛控制面：管理比赛、队伍、赛题版本、assignment 环境、接入凭据和计分。Sysbox 负责拓扑收敛，WireGuard 负责网络接入，Prometheus/Loki 负责指标与日志。

当前实现是 Go 模块化单体控制面、PostgreSQL、React/Vite 管理与选手门户。管理员可通过 UAAA OIDC 或离线本地账号登录；CyberField 负责比赛成员关系和资源授权。

## 快速开始

```sh
cp .env.example .env
# 填写主密钥、认证模式和基础设施配置；离线部署的本地账号配置见 docs/operations.md
make up
make health
```

生产更新前先备份并部署：

## 命令

统一入口 `./cyberfield`（CLI）；`make` 是它的薄别名，两者等价。

| 命令 | 作用 |
|---|---|
| `./cyberfield up [--service xxx]` | 起全套服务 / 只起单点（首次 build 镜像）|
| `./cyberfield down [--service xxx]` | 停全套 / 只停单点 |
| `./cyberfield state preflight ...` | 只读检查运行状态迁移 |
| `./cyberfield campaign {up,down,status,clean} -f xxx` | 读 yaml 建赛 / 归档 / 查状态 / 等待回收（多队多题；保留历史）|
| `./cyberfield scenario {up,down,status,clean} -s xxx` | 建赛 / 归档 / 查状态 / 等待回收（单队单题；保留历史）|
| `./cyberfield dsh <assignment_id>` | dsh 容器拨号→攻击→提交 flag |
| `./cyberfield reset` | 核对实例身份后归档比赛，等待资源释放；保留成绩、身份和记录 |

`make` 别名：`make up [SERVICE=xxx]`、`make campaign [ACTION=up\|down\|status\|clean] [F=xxx]`、
`make scenario [ACTION=...] [S=xxx]`、`make dsh A=xxx`、`make reset`。

单点服务名（`--service` / `SERVICE=`）：`sysbox-api`、`sysbox-agent`、`sysbox-postgres`、
`tetragon`、`cyberfieldd`、`cyberfield-wg`、`cyberfield-obs`、`postgres`。

## 比赛定义（YAML）

`campaigns/*.yaml` 定义一场比赛；赛题短名见 `scripts/lib.py` 的 `SCENARIOS` 映射
（`L1-struts2` / `L2-struts2-records` / `L2-edge-portal-records` / `L3-ecommerce` /
`L3-five-tier` / `L3-tree-alpha`）。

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
mode: offensive
reset_max: 1                    # 每个红席可自助重置次数；0 禁用
reset_cooldown_seconds: 0
matches:
  - scenario: L1-struts2
    red_team_id: team-a
    blue_team_id: team-b          # offensive 可省略；adversarial 必填
```

生产更新前先执行 `make backup-db`，再执行 `make deploy`。

权威文档：

- [架构](docs/architecture.md)：模块边界、身份、生命周期和清理语义。
- [运行指南](docs/operations.md)：配置、测试、部署、迁移和故障处理。
- [比赛定义](docs/campaign-definition.md)：Campaign YAML 字段与时间窗口。
- [API 安全](docs/design/api-security.md)：浏览器 session、Agent opaque token、服务身份和权限边界。

## 比赛流程

```text
导入赛题 → 创建比赛（offensive / adversarial）→ 登记队伍并 finalized Match/Seat → 开赛
    → assignment 收敛 → 红席攻击、提交 flag / 蓝席只读观测与导出
    → 按策略请求 reset，generation 切换 → 归档
    → 异步释放 topology、lease、package 和 subnet
```

比赛状态是 `draft → committed → open → closed → archived`。`committed` 只冻结配置，不启动环境；执行“开赛”进入 `open` 后才开始收敛和分配运行资源。归档不删除成绩、事件或比赛配置；只有 `assignment_cleanup=complete` 才显示资源已经清理。

每个 finalized Match 绑定一个 assignment。offensive 的蓝席可选、只读；adversarial 要求红蓝席位。选手门户按当前队伍在该 Match 的席位进入独立页面：红席看赛题、接入包、提交和 reset；蓝席看当前/历史 generation 的观测和归档导出。页面隐藏不是授权依据，后端每次请求仍按 finalized Seat 检查。

赛题从目录导入：

```sh
./cyberfield scenario templates
./cyberfield scenario import --template L1-struts2
./cyberfield scenario import --dir ./my-scenario
```

Go 的 `cmd/` + `internal/` 必须在 module 根（import 路径 `github.com/pku-asal/cyberfield/internal/...`），
因此不采用 `apps/` 式前端 monorepo 分组——`web/` 作为唯一的非 Go 应用自包含在顶层。

比赛由 YAML 驱动：

```sh
./cyberfield campaign up -f campaigns/campaign.example.yaml
./cyberfield campaign status -f campaigns/campaign.example.yaml
./cyberfield campaign down -f campaigns/campaign.example.yaml
```

## 认证与提交

管理员浏览器登录使用 UAAA OIDC 或本地超管密码，均建立 HttpOnly session。队伍加入凭据只用于建立队伍 session；它不是通用 API token。

Agent 使用页面创建的 assignment 范围 opaque token：

```http
POST /v1/contestant/assignments/{assignment_id}/submit
Authorization: Bearer <CYBERFIELD_API_TOKEN>
Content-Type: application/json

{"flag":"..."}
```

网页赛题页面支持单条或批量提交，批量最多 20 个 flag，逐条显示结果。成功、错误和重复提交分别处理，失败请求可以单独重试。

## dsh

`deploy/dsh` 是一个共享镜像，含两个 target：

- `web`：交互式 DeepSeek Harness 控制台（人在环），供选手手动测试。
- `headless`：`dsh --profile headless`，供仓库 E2E harness 调用，是 `e2e-dsh` 全流程的选手侧 driver。

它不是 CyberField 服务，也不由比赛控制面管理。选手从门户下载 `AGENTS.md` 和 `wg0.conf`，在 dsh 工作区中读取说明、连接 WireGuard，并使用 Agent API token 提交 flag。

```sh
# 交互式 web
docker compose --env-file .env.dsh -f deploy/dsh/web/compose.yaml up --build

# 全流程 E2E（见 tests/e2e/README.md）
make test SUITE=e2e-flow  # 隔离完整栈 reference 选手
make test SUITE=e2e-live      # 指定平台，需 E2E_BASE_URL/E2E_TOKEN_FILE
make test SUITE=e2e-dsh       # headless dsh，需模型网关密钥
```

平台只使用 `.env`；dsh-web 使用从 `.env.dsh.example` 创建的 `.env.dsh`。模型密钥由当前进程环境显式提供，不自动加载 dsh-web 配置。

## 代码结构

```text
cmd/                  服务入口与依赖装配
internal/core/        无 IO 的领域模型和决策
internal/app/         用例编排与端口
internal/adapter/     HTTP、PostgreSQL、UAAA、Sysbox、WireGuard
web/                  React/Vite 管理与选手门户
migrations/           身份 v2 基线及其后的只追加 PostgreSQL 迁移
campaigns/scenarios/  赛题 bundle
deploy/               Compose 与 dsh（web/headless）
tests/                架构、契约、脚本与 E2E 测试
```
