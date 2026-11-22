# 服务身份与部署约定（检测服务、评分服务与比赛平台）

状态：设计，实施中。范围：让检测服务、评分服务和比赛平台之间的交互用同一种身份模型，
并让它们能用 compose 以统一约定部署。实现完成后，现行规则并入 [检测指南](../detection.md)、
[蓝队扣分契约](../blue-team-penalty-contract.md)、[评分与审计](../scoring-and-audit.md) 和
[deploy/detection/README.md](../../deploy/detection/README.md)，本文随之删除。

## 问题

1. 评分服务读平台时用管理员浏览器 session（8 小时，需要人换），写平台时用服务凭据，两套身份。
   平台上只有 `GET /v1/assignments/{id}/runtime` 真正只给管理员；B 榜目标和快照已经能被服务凭据读，
   但靠的是一个没有说明的副作用（写权限顺带能读）。
2. 权限只能靠“谁能读什么”的零散判断拼出来，没有一张表。
3. 凭据靠人在页面上签发，配置分散在 `match.env`、`deploy/detection/.env.example` 和一个整目录挂载的密钥目录
   （检测容器能读到评分凭据，评分容器能读到检测的游标密钥）。
4. 评分服务的发布开关是 compose 里写死的命令行参数 `--publish`，不是配置。

## 决定

### 一个工作负载一个服务身份，权限一次说清

比赛级服务凭据（绑定一场比赛，不绑定队伍或 Assignment）的权限：

| scope | 工作负载 | 允许 |
| --- | --- | --- |
| `analysis:observations:read` | 检测服务 | 不变：读环境清单、代次目录、观测查询和归档导出 |
| `scoring:read`（新） | 评分服务 | `GET /v1/campaigns/{id}/b-score/targets`、`GET /v1/b-score/snapshot`、`GET /v1/assignments/{id}/runtime`（服务视图，见下），仅限本场比赛 |
| `scoring:adjustment:write` | 评分服务；绑定蓝队席位的服务 | `POST /v1/scoring-adjustments`，不变；绑定蓝队席位的服务仍可读取自己席位的目标 |

规则：

- `scoring:read` 只能签发给比赛级凭据（要求绑定比赛，不能绑定队伍、Assignment 或 generation），和现有
  `analysis:observations:read` 同样不可委托给其他范围。
- 比赛级的 `scoring:adjustment:write` **不再**顺带读取目标或快照，要读就签发 `scoring:read`；
  `analysis:observations:read` 也不再读取 B 榜快照。绑定蓝队席位的服务读取自己席位目标的分支保持不变。
  这是有意的破坏性收紧：生产上还没有评分服务在跑，已签发的分析凭据只被检测服务使用。
- 服务通过 `GET /v1/assignments/{id}/runtime` 得到的是**服务视图**：只有 `assignment_id`、`generation`
  和每个代次的 `generation`、`diagnosis`、`has_runtime`（该代次有 worker 放置或运行操作），不含 worker、
  拓扑名、操作详情和重置信息。管理员视图不变。这个接口要求 Assignment 属于凭据绑定的比赛，否则 403。
- B 榜的发布方 `publisher` 仍由管理员在比赛成绩页配置一次（不可撤销），值必须等于评分凭据的服务身份。
  自动开通是后续方向，不在本次。

### 服务画像

| 画像 | 服务身份（subject） | scope | 只用于 |
| --- | --- | --- | --- |
| 检测 | `detection` | `analysis:observations:read` | 检测服务 → 平台和 gateway |
| 评分 | `scorer` | `scoring:read`、`scoring:adjustment:write` | 评分服务 → 平台；B 榜 `publisher` 取 `scorer` |

凭据名建议 `<画像>-<比赛简称>`（如 `scorer-1120`），到期晚于 B 榜 `accept_until`。

### 评分服务只用一张凭据

评分服务不再有 cookie：读和写都用同一张 Bearer 服务凭据，另有一张检测服务的查询 token 读告警。
发布是配置，不是命令行参数：`BSCORE_MODE=preview|publish`，缺省 `preview`（只读，不需要发布权限的预览）。

### 配置约定（12-Factor）

- 配置只来自环境变量；密钥只来自文件，变量名以 `_FILE` 结尾，不进镜像、仓库和变量值。
- 命名：`<服务>_PLATFORM_URL`、`<服务>_CAMPAIGN`、`<服务>_INTERVAL`；访问平台的凭据 `<服务>_PLATFORM_TOKEN_FILE`；
  服务自己 API 的 token `<服务>_API_TOKEN_FILE`；评分服务读检测服务用 `BSCORE_DETECTION_TOKEN_FILE`。
  检测服务的 `DETECTION_ANALYSIS_TOKEN_FILE` 改名为 `DETECTION_PLATFORM_TOKEN_FILE`。
- compose 用顶层 `secrets:`，每个服务只列出自己要用的密钥，不再整目录挂载：

| 密钥文件（在 `DETECTION_SECRET_DIR` 下） | 检测 | 评分 |
| --- | --- | --- |
| `detection-platform-token`（分析凭据） | ✓ | |
| `detection-api-token`（查询 token） | ✓ | ✓（作为 `BSCORE_DETECTION_TOKEN_FILE`） |
| `detection-cursor-key` | ✓ | |
| `scorer-platform-token`（评分凭据） | | ✓ |

- compose 项目用 profile 区分：默认只起 `detection`；`scoring` profile 起常驻的 `scorer`。镜像标签和部署目录用同一个提交短 SHA。
- 一个 `.env.example` 列出全部变量、含义和缺省值。

### 评分服务的部署形态

常驻服务，和检测服务一样 `restart: unless-stopped`，按 `BSCORE_INTERVAL` 轮询（缺省 3600 秒，比赛中建议 300 秒）。
它无本地状态要保住（报告文件只是历史），发布请求用确定性的 `request_id`，失败保留平台上的原比例，所以重启和重复执行都安全。
首次启用先 `preview` 运行一轮核对，再把 `BSCORE_MODE` 改为 `publish` 并重建该服务。

## 验收

- Go：服务身份校验、三个接口的授权矩阵（管理员、`scoring:read`、只有 `analysis`、只有比赛级 `write`、绑定蓝队席位的 `write`、
  其他比赛的 `scoring:read`）、runtime 服务视图字段和跨比赛拒绝；OpenAPI 同步。
- Python：评分服务只带 Bearer 凭据访问平台，`preview` 不发布，`publish` 才发布；compose 配置校验（每个服务只有自己的密钥）。
- 真实栈：`make e2e-multihost-detection` 改用评分服务凭据，不再使用管理员 session 读平台。
- 未运行、跳过或失败的检查如实记录，不记为通过。

## 范围外

自动开通服务凭据和 B 榜 `publisher`（服务画像的声明式开通）、把评分并入检测服务、由平台自己计算 B 榜。
