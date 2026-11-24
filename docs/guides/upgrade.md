---
title: 升级与回滚
description: 升级、回滚与只读预检，以及旧实例的命名迁移和有意保留的兼容。
---

# 升级与回滚

升级前先做只读预检，回滚以备份为准。迁移 041 到 044 在 1120 联测关闭前不得上生产，见[迁移表](../reference/migrations.md)。

## 升级与回滚

数据库迁移追加且固定校验和。迁移 `019_match_aggregate.sql` 对迁移前数据库有空 Campaign 要求；含旧比赛的实例应保留兼容版本并按[发布与回滚](#发布与回滚)审计路径，不能删除业务行来强行通过。已完成该迁移的实例不因本次品牌或目录整理而重新建库。

已发布迁移的共同约束：升级前完整离线备份，在隔离数据库演练同一迁移；API、gateway 与前端使用同一版本；不要删除迁移或 journal 行来回退，恢复使用匹配版本与备份。

- `028_scenario_release.sql`：在现有比赛结束后升级，先验证迁移与接入清理；仅同步源代码不代表功能上线。前置检查与关闭语义见[赛题发布与解锁](run-a-competition.md#比赛结束后的验证与上线检查)。
- `029_unified_browser_auth.sql`：需要维护窗口；保留账号、队伍与成绩 ID，旧浏览器会话、旧队伍 token 和旧队伍主体 Agent 凭据失效；由管理员重新签发邀请。不要在活跃比赛执行。
- `030_submission_audit.sql`：新增提交审计与摘要索引，不重写旧成绩，也不能补出升级前未记录的失败提交；生产容量与保留范围见[并发提交与审计](../concepts/scoring-and-audit.md#并发提交与审计)。

备份必须覆盖两个数据库、Sysbox home、规范观测归档及 ownership、消费者状态、取证包和服务身份。完整操作统一见[备份与恢复](backup-restore.md#备份与恢复)。

### 发布与回滚

发布前记录源码提交、镜像 digest、数据库迁移状态、活动实例身份与未完成 journal。旧服务名升级先执行[服务名过渡要求](#旧实例升级)，不能直接用默认 deploy 启动第二套控制器。只有兼容当前 schema 和持久状态的镜像才能回滚；禁止删除迁移行、重置游标或清空 journal 来运行旧二进制。

- `022_local_registration.sql` 引入密码账号和会话类型；不要回退到不能识别它们的程序。
- 动态赛题使用 `025_campaign_scenario_changes.sql`。曾独立应用其他编号草案的实例须单独审计，不能修改已发布校验和。
- 现行目录删除规则以所在分支实现为准；未进入 main 的 dev 行为或迁移不能当作 main 能力，也不能直接应用到 main 实例。

### 升级到数据库登记的 worker（迁移 042）

靠 `SYSFIELD_SYSBOX_WORKERS_JSON`、`SYSFIELD_GATEWAYS_JSON`、`SYSFIELD_OBSERVATION_WORKERS_JSON` 等环境变量登记 worker、没有设 `SYSFIELD_WORKER_REGISTRY=database` 的旧实例，升级到包含 `042_workers.sql` 的版本后用 `./sysfield worker import --admin <已批准管理员>` 一次性迁入数据库，再重建 `api` 与 `gateway` 并删除环境文件里的旧变量；步骤与边界见[管理 worker](workers.md#登记保存在数据库里迁移-042)。迁移 041 到 044 的生产约束见页首。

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
[`services/match/api/sysbox-runtime-compat.v1.json`](../../services/match/api/sysbox-runtime-compat.v1.json)，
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

### 升级到独立 Sysbox 与失败收尾（迁移 037、038、039）

适用于从迁移 036 及更早的 sysfield、早于 `81d878f8` 的 Sysbox 升级；目标版本应不早于 Sysbox `c530cadc`。两者在同一个维护窗口内一起更换：新的控制面依赖 Sysbox 关闭失败的 Run 并在 Destroy 时清点宿主；只换一边时，失败的环境仍会卡住。

**前提：实例里没有任何拓扑。** 所有比赛已归档且 `assignment_cleanup=complete`，各 Sysbox 的 `GET /v1/topologies` 为空。原因在 Sysbox 一侧：

- 防火墙策略证据的键从 inode 改为命名空间生命期。新版本遇到旧格式的证据会拒绝操作并报告“需要验证迁移”，不提供自动迁移，所以带防火墙策略的旧拓扑升级后既不能继续使用也不能销毁。不要删除 `/var/lib/sysbox/policy-evidence` 来解锁。
- 升级前留下的未结创建动作没有记录 provider。未结的是节点或路由器时，Destroy 要求宿主上注册的全部节点 provider 都能清点；只运行 Docker 的宿主会因 libvirt 不可用而失败。

旧版本上已经卡住、无法销毁的拓扑不满足这个前提，也没有就地解法：保留该实例和证据，在新实例上继续比赛，另行安排清理。

步骤：

1. 记录源码提交、镜像 digest、迁移状态；离线备份；运行上面的只读预检，结论必须是 `compatible`。
2. 确认前提成立。任一 Sysbox 仍列出拓扑，或 `assignment_runtime_operations` 里有不在 `succeeded`、`handed_off` 的行，就停下。
3. 停止控制面与 Sysbox 的全部服务，更换两边的镜像。Sysbox 的 `sysbox` 与 `sysbox-netns` 必须来自同一镜像；宿主内核需要支持 netns cookie。
4. 启动。控制面启动时应用 037（放置记录）、038（释放的重试次数）与 039（失败类别）。不配置 `SYSFIELD_SYSBOX_WORKERS_JSON` 时，原有的那套 Sysbox 就是名为 `local` 的唯一 worker，无需其他改动。需要多台 worker 时，新部署设 `SYSFIELD_WORKER_REGISTRY=database` 并用 `worker add` 登记；仍靠环境变量登记的旧实例见下一节。
5. 用一场测试比赛验证：开赛、环境就绪、重置一次、归档、清理完成。

升级后的行为变化：

- 释放失败的行会自动重试，`blocked` 的 apply 按失败处理，见[资源执行与诊断](../runbooks/resource-shortage.md#资源执行与诊断)。如果违反前提带着 `failed` 的释放行升级，控制器会在第一轮就重新提交它。
- 失败的 Apply 与 Destroy 立即结束，不再占用拓扑到租约到期。

回滚只在新版本尚未执行过任何 Run 时可行，并且要用升级前的离线备份恢复数据库。之后不能回滚：旧程序不能在迁移 038 之后的库上运行，旧 Sysbox 读不了带 `destroy:` 处置的动作日志，也不读取新格式的策略证据。

验证边界：恢复套件、offensive 全流程与多宿主正常路径在新实例上通过；**从旧版本到新版本的升级本身尚未在真实旧镜像上演练**，以上前提与步骤来自两侧代码和文档，上线前应在隔离实例上用实际旧镜像走一遍 `make release-rehearsal`。执行宿主的状态盘必须能在执行授权寿命（默认 30 秒）内完成写入；否则 worker 的 Sysbox API 会停顿到授权过期，Apply 被取消。Sysbox `c530cadc` 起，这类中断按失败重建，不再被判为赛题断言失败。历史验收结果见[变更记录](../project/changelog.md)。

### 有意保留的历史兼容

- 已发布 SQL 内容和校验和、已发布赛题 bundle、镜像 digest、历史报告与观测原文不改写。一次性历史工具 `scripts/retire_legacy_demo.py` 的目标仍限定原 `cyberfield-demo`，不会随品牌更名指向其他实例。
- flag HMAC、接入包加密和比赛码加密的历史域字符串保持不变；改名不能使已存摘要和密文失效。
- 运行资源前缀 `cf-`、凭据前缀和接口 `cfwg0` 保持持久身份，不根据品牌重新分配网络或运行环境。
- 读取器接受旧 `process.cyberfield_node`，新源写 `process.sysfield_node`。双字段不一致时报错；新源清除输入中的两个保留字段后重新归属。
- 观测盘在新卷标不存在时，可验证旧 `.cyberfield-observation-volume`；新标识存在但错误时不能退回旧标识绕过检查。
- 外部 Sysbox 可报告 `sysfield-runtime-v1` 或旧 `cyberfield-runtime-v1`，两者均必须满足同一 durable Apply、Destroy、cleanup、single API 和 claim replay 能力门槛。不会自动更新外部 Sysbox。
- 旧 cookie 不再作为认证凭据；`sysfield_team_session` 不再签发或读取，访问会话入口时与旧 `sysfield_session` 一并清除，用户需要重新登录。旧主题偏好一次性迁入新键。
- 备份工具认识旧控制器/消费者标签和身份文件路径；默认启动拒绝 `CYBERFIELD_*`，避免静默忽略旧配置。

这些兼容点只用于读取既有状态，不是继续提供两套产品入口。旧 `.cyberfield/` 和备份目录仍被 Git/Docker 排除。

### 旧实例升级

升级前停止该实例全部写入者，使用旧兼容版本完成完整离线备份，记录 project、数据根、实际 Docker 卷、数据库身份、镜像 digest 和未完成 journal。不要同时运行两套控制器或 WireGuard，不使用 `down --volumes`。

在私有目录转换配置：

```sh
./sysfield migrate-config --source /private/legacy.env --output /private/sysfield.env
```

工具只创建权限 0600 的新文件，不覆盖源文件、不运行 Docker、不移动数据。它只改配置键，保留原有值与 project/data root；要求源文件明确提供绝对数据根，拒绝混用或重复的新旧键、冲突的实例选择器；含旧变量名的插值必须先人工解析确认，工具不会猜测或输出失效引用。

转换文件为旧默认部署补充数据库身份及四个改名卷的显式映射。**这只是旧默认布局的候选值**：若原实例用自定义卷名、数据库或仅在进程环境中提供配置，必须对照实际容器/备份修正后使用。其他未改名卷仍由原 project 解析；不能改 project 来迁移它们。

重新构建应用和固定版本 Tetragon 镜像，旧二进制不会读取 `SYSFIELD_*`。镜像标签、OIDC client ID、公开 URL 等配置值不由转换工具猜测或替换。部署时明确传入新配置，确认容器挂载的是原卷，而不是新建空库。保留原主密钥、WireGuard 私钥和两种服务身份文件。

恢复后核对数据库、历史成绩、旧接入包读取、归档读取、源 ready 与消费者游标，再进行隔离验收。旧登录会话需重新登录；不要为测试清零生产游标。Prometheus 使用新 `sysfield_*` 指标名，旧历史序列仍保留，但默认图表不拼接跨版本序列。

如希望物理数据库、卷和数据根也不含旧名，应另做离线导出/恢复到新实例，验证后切换；本次源码更名不自动改名或删除任何实际资源。回滚使用原配置、匹配镜像及完整备份，不重写迁移历史。
