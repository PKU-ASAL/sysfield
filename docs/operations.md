# 日常运维

首次安装见[部署指南](deployment.md)，比赛管理见[比赛运行](campaign.md)。本文只描述当前分支的运行与恢复要求，不以历史报告中的机器状态或测试次数证明当前实例健康。

## 配置与部署

从 `.env` 读取实例身份，服务名见[兼容说明](deployment.md#当前名称)。默认 profiles 为 `access observe`；启用观测前必须完成[独立磁盘准备](observation.md#观测磁盘安全门槛)。

```sh
make config-check
make status
make health
make logs SERVICE=api TAIL=100
```

检查其他实例时提供对应 `ENV_FILE=/absolute/path/to/instance.env`；配置文件、project、数据根及数据库卷必须属于同一实例。`make health` 默认使用 `SYSFIELD_AUTH_ORIGIN`，显式 `WEB_URL` 可覆盖健康探测地址，不代表真实环境或观测事件已完整验收。

## 应用入口与发布范围

生产 Web 镜像只包含比赛 UI，不再构建公开网站或 Benchmark。公开内容独立迁至 sysevolve-project-page，比赛入口继续使用原实例、服务名和数据卷。见[应用部署](deployment.md#独立域名与应用入口)。

`make deploy` 先构建再更新 `api gateway web`，不重启其依赖。只修改前端时：

```sh
make deploy SERVICE=web
```

使用**已有镜像**发布时先在受保护的 `.env` 中配置已验证的 `SYSFIELD_WEB_IMAGE`，通过统一 Compose 入口避免重新构建：

```sh
python3 scripts/compose.py --env-file .env -- up -d --no-deps --no-build web
make health
```

`make restart` 仅重启进程，不能替代重建或配置更新。`make down` 停止栈并保留数据卷，不执行比赛归档。nginx 使用 Docker DNS 按请求解析上游，重定向保持公开 origin。

## 升级与回滚

发布前记录源码提交、镜像 digest、数据库迁移状态、活动实例身份与未完成 journal。旧服务名升级先执行[服务名过渡要求](deployment.md#旧实例升级)，不能直接用默认 deploy 启动第二套控制器。只有兼容当前 schema 和持久状态的镜像才能回滚；禁止删除迁移行、重置游标或清空 journal 来运行旧二进制。

- `019_match_aggregate.sql` 不导入迁移前的比赛历史；含旧 Campaign 的实例需保留兼容版本或先完成离线备份与迁移规划。已升级实例按后续迁移正常升级。
- `022_local_registration.sql` 引入密码账号和会话类型；不要回退到不能识别它们的程序。
- 动态赛题使用 `025_campaign_scenario_changes.sql`。曾独立应用其他编号草案的实例须单独审计，不能修改已发布校验和。
- 现行目录删除规则以所在分支实现为准；未进入 main 的 dev 行为或迁移不能当作 main 能力，也不能直接应用到 main 实例。

### 只读升级兼容预检

维护窗口内先运行只读预检，再决定是否替换镜像。它复用实例解析、只读 journal
诊断和迁移校验，不建立第二套 journal，不写数据库，也不启动、停止或修改运行资源：

```sh
python3 scripts/upgrade_precheck.py \
  --project YOUR_INSTANCE_PROJECT \
  --env-file /absolute/path/to/instance.env \
  --sysbox-url http://127.0.0.1:39876 \
  --target-declaration /absolute/private/sysbox-target-declaration.json \
  --backup /absolute/private/new-offline-backup \
  --evidence /absolute/private/upgrade-precheck.json
```

退出码 `0` 仅表示结论为 `compatible`，`1` 表示 `blocked`，`2` 表示 `unknown`
或工具错误。报告至少包含当前版本身份、目标不可变镜像身份、当前/目标协议与能力、
schema 与迁移校验状态、未完成操作摘要、证据采集时间和阻断原因。`compatible`
要求全部必需检查通过；任一未知即 `unknown`，不能当作升级许可。

兼容证据分两类：当前端点实际返回的 `/v1/capabilities`，以及目标版本随发布提供、
经契约测试验证的能力声明。旧端点结果不能证明目标版本支持某能力；目标声明缺失、
无法解析或镜像身份不可验证时报告 `unknown`。当前只有一个 Sysbox 镜像时，
`SYSBOX_IMAGE` 若是 tag，可用 `--observed-images` 提供只读的
`docker image inspect` 摘要（`api`、`host_supervisor`、`agent`）；三者必须指向
同一不可变镜像。结构化规则在
[`services/match/api/sysbox-runtime-compat.v1.json`](../services/match/api/sysbox-runtime-compat.v1.json)，
Go 启动准入测试、OpenAPI 能力 schema 与预检脚本共同受其约束。目标版本随发布提供
的声明至少包含以下字段，其中镜像必须写成不可变 digest：

```json
{
  "declaration_version": "sysfield.sysbox-target-declaration.v1",
  "release": "<target release id>",
  "protocol": "sysbox-runtime-v1",
  "capabilities": {
    "durable_apply": true, "keyed_destroy": true, "cleanup_inspection": true,
    "single_api_execution": true, "claim_replay": true,
    "cleanup_receipt_protocol": 1, "run_error_protocol": 1
  },
  "images": {
    "api": "sha256:0000000000000000000000000000000000000000000000000000000000000000",
    "host_supervisor": "sha256:0000000000000000000000000000000000000000000000000000000000000000",
    "agent": "sha256:0000000000000000000000000000000000000000000000000000000000000000"
  },
  "unfinished_operations": {
    "in_progress": true, "uncertain_admission": true,
    "inputs_required": true, "cleanup_confirmation": true
  },
  "legacy_cleanup_receipts": {"compatible": true, "plan": "<verified compatibility handling>"},
  "recovery": {"backup_restore_compatible": true}
}
```

`unfinished_operations` 的四个核心键必须显式给出。可选的 `expired_unconfirmed`、
`confirmed_failed` 只有在目标版本具备经验证的继续处理方案时才设为 `true`；
`blocked` 与 `unknown` 永不视为可自动继续，始终阻断。

阻断项包括：实例/数据根/数据库归属不一致、执行组件镜像不一致或不可验证、
目标协议或必需能力不满足、已发布迁移校验和不一致或目标不认识当前 schema、
未完成操作无法由目标版本明确继续、旧 Destroy 缺少目标所需回执且没有经验证的
兼容方案、恢复准备证据不完整。`--backup` 会用现有 manifest 校验器只读核验；
没有备份或目标未声明恢复兼容性时报告 `unknown`。

报告绑定实例、目标声明摘要和一次观测快照，并带 `collected_at`、`valid_until`
与默认 300 秒的 `max_age_seconds`。`--verify-evidence` 可在之后重新校验：

```sh
python3 scripts/upgrade_precheck.py --project YOUR_INSTANCE_PROJECT \
  --env-file /absolute/path/to/instance.env --sysbox-url http://127.0.0.1:39876 \
  --verify-evidence /absolute/private/upgrade-precheck.json
```

过期、快照不一致、实例或目标不匹配、或结论非 `compatible` 都返回无效。
第一期只支持维护窗口内升级：发现未知操作或旧回执缺口时阻断，不自动销毁资源、
不修改 journal、不伪造回执，也不能删除迁移或 journal 行来兼容旧二进制。
本预检不替代控制器启动时的能力准入，也不是长期升级许可；混合版本运行、
零停机、主备切换与自动数据修复不在本阶段承诺范围内。

### 显式可见性升级

赛题必须声明 `contestant_view` 与 `contestant_observation`。仓库文件更新只生成新 revision，不修改已发布记录。缺少字段的旧 revision 会在接入和读取时被拒绝；保持旧实例在兼容版本完成比赛，再发布显式策略 bundle。不能原地改写历史 revision、digest、Assignment 或 journal。

归档导出 gateway 的权限与现有取证 ZIP 属主属于恢复边界。新 ZIP 使用服务组 `10001` 和 `0440` 权限；升级保留已有文件的属主和校验和，不递归修改整个数据目录权限。

### 升级到独立 Sysbox 与失败收尾（迁移 037、038）

适用于从迁移 036 及更早的 sysfield、早于 `81d878f8` 的 Sysbox 升级；目标版本应不早于 Sysbox `c530cadc`。两者在同一个维护窗口内一起更换：新的控制面依赖 Sysbox 关闭失败的 Run 并在 Destroy 时清点宿主；只换一边时，失败的环境仍会卡住。

**前提：实例里没有任何拓扑。** 所有比赛已归档且 `assignment_cleanup=complete`，各 Sysbox 的 `GET /v1/topologies` 为空。原因在 Sysbox 一侧：

- 防火墙策略证据的键从 inode 改为命名空间生命期。新版本遇到旧格式的证据会拒绝操作并报告“需要验证迁移”，不提供自动迁移，所以带防火墙策略的旧拓扑升级后既不能继续使用也不能销毁。不要删除 `/var/lib/sysbox/policy-evidence` 来解锁。
- 升级前留下的未结创建动作没有记录 provider。未结的是节点或路由器时，Destroy 要求宿主上注册的全部节点 provider 都能清点；只运行 Docker 的宿主会因 libvirt 不可用而失败。

旧版本上已经卡住、无法销毁的拓扑不满足这个前提，也没有就地解法：保留该实例和证据，在新实例上继续比赛，另行安排清理。

步骤：

1. 记录源码提交、镜像 digest、迁移状态；离线备份；运行上面的只读预检，结论必须是 `compatible`。
2. 确认前提成立。任一 Sysbox 仍列出拓扑，或 `assignment_runtime_operations` 里有不在 `succeeded`、`handed_off` 的行，就停下。
3. 停止控制面与 Sysbox 的全部服务，更换两边的镜像。Sysbox 的 `sysbox` 与 `sysbox-netns` 必须来自同一镜像；宿主内核需要支持 netns cookie。
4. 启动。控制面启动时应用 037（放置记录）、038（释放的重试次数）与 039（失败类别）。不配置 `SYSFIELD_SYSBOX_WORKERS_JSON` 时，原有的那套 Sysbox 就是名为 `local` 的唯一 worker，无需其他改动。
5. 用一场测试比赛验证：开赛、环境就绪、重置一次、归档、清理完成。

升级后的行为变化：

- 释放失败的行会自动重试，`blocked` 的 apply 按失败处理，见[资源执行与诊断](#资源执行与诊断)。如果违反前提带着 `failed` 的释放行升级，控制器会在第一轮就重新提交它。
- 失败的 Apply 与 Destroy 立即结束，不再占用拓扑到租约到期。

回滚只在新版本尚未执行过任何 Run 时可行，并且要用升级前的离线备份恢复数据库。之后不能回滚：旧程序不能在迁移 038 之后的库上运行，旧 Sysbox 读不了带 `destroy:` 处置的动作日志，也不读取新格式的策略证据。

验证范围（单机 Docker 与两个 Firecracker worker，均为全新实例，sysfield `071ae3f4` 配 Sysbox `81d878f8`，2026-11-18）：`e2e-failure-recovery`、`e2e-offensive-full` 与 `e2e-multihost`（正常路径）各通过一次。`e2e-multihost` 此前在同一版本上失败过两次：worker guest 的磁盘文件所在的机械盘被其他负载持续占用时，worker 的 Sysbox API 停顿超过执行授权的寿命（默认 30 秒），Apply 被取消。执行宿主的状态盘需要能在这个时间内完成写入。Sysbox `c530cadc` 起，这类中断不再被报告为赛题断言失败，环境按失败重建；更早的版本会把它判为最终失败。**从旧版本到新版本的升级本身没有演练过**，以上前提与步骤来自两边的代码和文档；上线前应在隔离实例上用实际的旧镜像走一遍 `make release-rehearsal`。

## 比赛运行

账号审批、报名、配对、赛题增删、重置与结束操作见[比赛运行](campaign.md)。归档保留历史；只有 `assignment_cleanup=complete` 表示对应环境、接入和拓扑已释放，HTTP 202 仅代表持久受理。

### 管理员单环境暂停、恢复与归档

操作目标是一个 Assignment，不改变全场赛题目录或其他环境；红蓝共享环境会同时受影响。操作要求管理员会话、CSRF、原因、幂等键及确认时的 generation/control_version。

- 暂停：设置管理员锁、撤销接入与凭据，经 journal 停止资源；不是内存快照。
- 恢复：比赛仍在进行、暂停和 peer 注销完成后按原 generation 准备环境；不恢复旧凭据，不停掉别的环境腾位。失败环境仍需显式重置。
- 归档：永久退休该 Assignment，清理各 generation 的运行资源，保留成绩与证据；不自动生成取证 ZIP。

执行中的 reset 与控制操作互斥。控制器重启后从持久工作继续，不手工删除任务来解除状态。

## 资源执行与诊断

资源意图以数据库 journal 为准。未知受理不能换 key 重试；资源释放必须同时有运行完成与权威库存为空的证据。

管理端环境详情页的“运行位置”，或 `GET /v1/assignments/{assignment_id}/runtime`，给出一个环境在运行层的位置：每一代的拓扑名、所在 worker、最新一条运行日志（意图、状态、Run ID、错误码、尝试次数、已失败的重试次数）和诊断。它只读控制面自己的记录，不访问 worker。重置或清理迟迟不推进时，看最旧的一个诊断不是 `settled` 的代：

| 诊断 | 含义 | 处置 |
| --- | --- | --- |
| `in_progress` | 控制器仍在推进 | 等待 |
| `waiting_for_worker` | 没有可接收环境的 worker（`placement_unavailable`），或选定的 worker 拒绝接纳（`worker_admission_refused`）；尚未创建 Run | 检查 worker 清单、`cordoned`、`capacity`、worker 是否可达，以及该 worker 的 CPU/内存是否被同时运行的环境占满 |
| `awaiting_cleanup` | apply 在 worker 上失败，或被 worker 以内容冲突拒绝；拓扑保留到重建、reset 或归档接手清理 | 通常无需处置：未过期限且有重建预算时控制器自动换代重建；否则由管理员重置或归档该环境 |
| `retrying_cleanup` | 释放（暂停、重建清理、归档）在 worker 上执行失败。控制器每轮向该 worker 查询拓扑是否已释放，并按 30 秒起、逐次加倍、最长 10 分钟的间隔重新提交 | 等待；`retries` 是已经失败的次数 |
| `needs_recovery` | 同一释放已失败 5 次或更多。控制器仍按 10 分钟间隔继续重试 | 到所列 worker 上按拓扑名和 Run ID 排查。在 worker 上用该宿主的 Sysbox 把拓扑 Destroy 掉之后，控制器会在下一轮发现它已释放并自行推进，不需要修改数据库 |

在确认目标实例后，可使用只读诊断工具；地址应替换为该实例实际 Sysbox API：

```sh
python3 scripts/runtime_recovery.py \
  --project YOUR_INSTANCE_PROJECT \
  --env-file /absolute/path/to/instance.env \
  --sysbox-url http://127.0.0.1:39876 \
  --limit 10 \
  --evidence /absolute/private/runtime-evidence.json
```

退出码 0 表示检查完成，2 表示存在未知、变化或不完整证据。保留 journal、镜像身份和失败证据，修复供给后由兼容版本恢复。

## 观测查询与导出

Grafana 仅对管理员开放；蓝队使用按 Assignment 授权的观测工作区。在线 stream 查询使用时间范围和不透明游标，每段最长 24 小时。查询结束不证明规范归档无丢失。

完整观测导出读取 committed manifest；每块收到 checkpoint 后才确认，`complete=true` 才表示快照完成。主站不提供这些私有观测数据。

```sh
python3 scripts/observation_export.py \
  --base-url https://your-platform.example \
  --assignment assign-example \
  --token-file /private/path/to/read-token \
  --output /private/path/to/export
```

凭据须由当前环境的授权页面生成，不能使用队伍登录 token。重置后重新申请凭据，保留已经校验的下载内容用于续传。接口详情见 [OpenAPI](../services/match/api/sysfield.v1.yaml)。

### 已归档比赛取证包

Campaign 已归档且所有 Assignment 清理完成后，管理员可创建后台导出任务。任务生成含比赛配置、席位、成绩、事件、重置记录和各代规范观测的不可变 ZIP；证据缺失、截断或校验失败时任务失败。

在管理端取得仅用于该任务的短期下载凭据，保存到私有文件：

```sh
python3 scripts/archive_export.py \
  --base-url https://your-platform.example \
  --export-id TASK_UUID \
  --token-file /private/path/to/export-token \
  --output /private/path/to/campaign-export.zip
```

工具支持 Range 续传并校验整包 SHA-256。凭据过期时重新签发，保留 `.part`；包内 manifest 记录每项摘要。取证包不含 token 原文或运行私钥，但仍是受访问控制的证据。

## 备份与恢复

完整离线备份须覆盖比赛与 Sysbox 两个数据库、Sysbox home、`sysbox-security` 签名密钥及私有配置、`sysbox-agent` 身份/session、`sysbox-host` journal、规范归档及 ownership、消费者游标/状态、取证 ZIP、服务身份与配置。宿主 socket 是运行态，不归档；恢复时重建 root:32000、0750 的 `sysbox-socket` 目录，由 supervisor 重新创建 socket。先停止**所选实例**的非数据库写入者，再执行：

```sh
./sysfield state backup --env-file /absolute/path/to/instance.env --destination /absolute/private/new-backup
./sysfield state verify --source /absolute/private/new-backup
```

备份工具兼容旧控制器/exporter 标签，同一角色出现多个候选时拒绝继续。`make backup-db` 只导出比赛数据库，不是完整恢复包；备份中的凭据应与其他私有状态同等保护。

恢复到独立实例，保持匹配的配置、镜像和 journal；验证身份、席位、历史、规范归档及消费者状态，再验证新操作。新数据目录或空卷不能替代旧状态，不能把克隆租约接回生产数据面。

## 注册和发码

账号资格与比赛资格是两道门槛。密码注册可等待审批或核销管理员签发的单次邀请码；首次加入比赛另需比赛码。账号状态、会话与权限规则统一见[比赛模型](competition.md#账号与报名)。

## 验证

开发和测试命令统一见[贡献指南](../CONTRIBUTING.md#选择验证范围)。上线验证须记录本次实例、版本、失败证据与真实计数，不复制历史报告的成功结论。真实 Docker/Sysbox/WireGuard/Tetragon 验收在空闲隔离宿主串行执行。

## 观测磁盘安全门槛

独立磁盘、配额与健康判断统一见[观测存储](observation.md#观测磁盘安全门槛)。

### 本地 segment 封存基础接口

已关闭段封存和完整性边界见[观测存储](observation.md#封存与完整性)。

### 本地压缩维护进程

配置、磁盘开销和维护状态见[观测存储](observation.md#本地压缩维护进程)。以上入口保留旧链接兼容，不另行维护一份说明。

## 赛题发布功能升级

涉及 `028_scenario_release.sql` 的版本应在现有比赛结束后，先在隔离实例验证迁移和接入清理，再按正常发布流程更新。仅同步源代码不意味着功能已上线。升级前置检查、暂停映射修复和异步关闭语义见[赛题发布与解锁](campaign.md#比赛结束后的验证与上线检查)。

## 统一认证升级（029）

本次切换要求维护窗口。先完整离线备份并在隔离数据库演练迁移，确认管理员本地密码或 UAAA 登录可用。`029_unified_browser_auth.sql` 保留账号、队伍及成绩 ID，为无账号队伍生成待激活账号；旧浏览器会话、旧队伍 token 和旧队伍主体 Agent 凭据失效。管理员通过队伍页重新生成邀请，自行分发。

不要在活跃比赛直接执行此迁移。无需修改 Sysbox journal、flag 或环境代次。API、gateway、前端同版本升级；恢复使用匹配版本与完整备份，不删除迁移记录来回退。

## 提交审计升级（030）

`030_submission_audit.sql` 增加提交审计及 flag 摘要索引，不重写旧成绩，也不能补出升级前未记录的错误提交。升级前离线备份和隔离试迁移，API 与前端使用同版协议。生产容量、入口限流和审计保留范围见[并发提交与审计](scoring-and-audit.md#并发提交与审计)。

## 多宿主运行

worker 宿主、环境放置、清理证据、worker 网关与子网库存统一见[多宿主运行与接入](distributed-runtime.md)。

## 绑定 Assignment 的私有输入

最新 Sysbox host-supervisor 使用固定环境，旧 Agent 的自定义环境变量不应作为凭据通道。常规业务可将 HCL 引用改为 `secret://input/<name>`，由管理员在私有部署环境设置 `SYSFIELD_RUNTIME_INPUTS_JSON`：对象键为 assignment ID，值为 `{ "revision": "<完整 Sysbox sha256 revision>", "inputs": { "<名称>": "<私有值>" } }`。先发布、创建 assignment，再配置凭据，最后显式开场；明文不进入场景包或应用数据库。

绑定仅适用于指定 assignment 和不可变 revision；不能覆盖 `team_index` 或现有 flag 输入。首次准入与历史代际重放使用同一来源，全部值计入原有输入摘要。已接受操作未结束前移除或更换值会被摘要检查拒绝，不能用配置变更重放另一份秘密。配置错误不回显输入值。该入口是受信任部署配置，不是参赛者 API，也不向新场景自动授予旧凭据。

## 多选队伍导出激活链接

在比赛的队伍页面勾选未激活队伍，支持选择当前页或全部筛选结果；选中数量包含
其他分页及筛选前的选择，可用“清空选择”重置。每批最多 500 队。
点击“导出激活链接”并确认后，平台重新签发所选队伍邀请，旧的未使用邀请失效。
CSV 仅包含本次成功签发队伍；页面显示跳过数量和原因。

后端在事务中重新检查激活状态，已激活、未批准或存在登录凭据的队伍跳过；
未选队伍不受影响，不修改任何登录 Token、会话或 Agent 凭据。
不属于本场比赛的 ID 会使整批失败。邀请最多有效 24 小时，不晚于比赛结束。

此功能不保存可重复下载的文件，也不自动重试写请求。响应丢失或下载失败时，
先核对状态；再次确认会重新签发并使上一批未使用链接失效。CSV 包含邀请凭据，
请保管并通过受保护渠道分发，不放入代码库或公开目录。

## 分析服务与 B 榜接入

管理员在“服务凭据”选择比赛后签发只读分析、B 榜发布或明确的组合权限；全局凭据仅由超级管理员管理。
比赛只读分析包含本场保留的历史、退休和 admin-only 遥测，不改变普通蓝队权限。
凭据只显示一次，轮换先签发并部署新凭据，再撤销旧凭据；scope 不随名称自动扩大。

启用 B 榜时，在比赛成绩页配置稳定的发布服务身份和接收截止时间（不得早于比赛结束）。
独立分析模块读取目录及证据、计算环境默认或指定 objective 的最终比例后 POST 指令；平台不计算告警数量或阈值。请求必须携带 `deduction_basis_points`，即使比例为 0；省略 `objective_key` 设置环境默认比例，提供它设置单目标覆盖；使用 `use_environment_default=true` 和 0 比例恢复该 objective 继承环境默认值。环境和每个 objective 的版本分别递增。
可从 B 榜环境详情读取已接收/已应用版本，重试使用同一个 request_id 和 payload。
多个检测器必须在外部合并，由一个权威发布方发送最终比例。

迁移 035 创建 B 配置、指令历史及派生结果，036 增加 objective 比例和独立版本；按正常备份/升级流程执行，不改历史迁移。
当前只完成本地数据库、接口与浏览器验证；真实分析模块、生产吞吐和实机数据链路仍需独立验收。
