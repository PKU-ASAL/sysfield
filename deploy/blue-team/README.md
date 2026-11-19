# 蓝队评测链路部署

这是独立于 sysfield 基础栈的 Compose overlay，包含三个进程：

- `blue-penalty-worker`：每 30 秒拉取观测导出、运行规则、写入账本；
- `blue-penalty-ledger`：只读提供版本化账本给平台轮询；
- `blue-platform-publisher`：轮询账本并提交 B 榜扣分指令。

配置 Flag 提交快照后，worker 用首次成功提交切分业务日志，逐区间独立检测，首次读到提交时关闭归因窗口并暂计业务分，到达 `BLUE_SETTLE_DELAY` 后结算并锁定该 Flag。未关闭尾部的无标签告警只写入 `ledger.unattributed.jsonl`。未配置快照时，worker 使用原有的显式检查点归因。

## 按蓝队部署

先升级平台。每个 `(campaign_id, team_id)` 使用一份私有 env 文件和一个唯一的 Compose 项目名。从 `.env.example` 复制配置，填写蓝队 ID、观测导出 URL、Flag 基分映射、target map 和两种凭据。

- `SYSFIELD_OBSERVATION_EXPORT_TOKEN` 使用对应环境蓝席签发的 `observations:export` 凭据，仅供 worker 使用。
- `SYSFIELD_BSCORE_TOKEN` 使用管理员签发的 `scoring:adjustment:write` 服务凭据。签发时设置 `campaign_id` 和蓝席的 `team_id`，`service` 与 campaign B 榜配置的 `publisher` 一致，仅供 publisher 使用。
- 基分文件是以检查点 ID 为键、以非负整数为值的 JSON 对象，例如 `{"flag-01": 100, "flag-02": 150}`。业务日志归一化后的检查点 ID 须与该文件及 [target map 示例](../../scripts/blue_team/target-map.example.json)中的 `scope=checkpoint` 条目 ID 一致。每条绑定使用平台返回的 assignment、revision、generation 和 `objective_key`。
- 观测导出和平台 URL 必须从容器内可达。此 Compose 入口每队配置一个观测导出 URL。需要采集多个环境时，worker CLI 支持重复传入 `--export-url`，各 URL 必须对同一蓝队授权且能用同一个导出凭据访问。B 榜目标发现独立于观测导出配置。

```bash
docker compose -p campaign-01-blue-a --env-file /private/blue-a.env \
  -f deploy/blue-team/compose.yaml up -d --build
```

同一队的后续 Compose 命令使用相同的 `-p` 和 env 文件。默认卷为 `<project>_blue-penalty-state` 和 `<project>_blue-penalty-exports`，分别保存账本及进度状态和导出缓存。保留各项目的私有默认网络，使 `blue-penalty-ledger` 服务名只解析到本队账本。需要接入共享平台网络时，把 worker 和 publisher 额外接入该网络。

## 按提交归因

在平台运维侧定期导出完整快照。`--team-id` 使用该环境的提交队伍 ID，`--opened-at` 使用该环境代次实际开放的时间。

```bash
python3 -m scripts.blue_team.flag_submission_snapshot \
  --platform-url "$SYSFIELD_PLATFORM_URL" --session-cookie \
  --campaign-id "$CAMPAIGN_ID" --team-id "$SUBMITTING_TEAM_ID" \
  --assignment-id "$ASSIGNMENT_ID" --generation "$GENERATION" \
  --opened-at "$ENVIRONMENT_OPENED_AT" --output /private/submissions/flag-submissions.json
```

仅在导出进程中设置 `SYSFIELD_ADMIN_TOKEN`。在蓝队 Compose 环境文件中设置 `BLUE_SUBMISSION_STATE_DIR=/private/submissions`、`BLUE_SUBMISSION_STATE=/data/submissions/flag-submissions.json`，并在提交队伍与账本队伍不同时设置 `BLUE_SUBMISSION_TEAM_ID`。目录应专用于该队快照，且 worker 进程需有读取权限。快照的 assignment、generation 应与观测导出 URL 一致。worker 每轮读取快照并拉取观测，再锁定本轮已有提交。锁定后到达的历史日志不会计入已锁定的业务扣分。

## 接入采集器脚本导出

让采集器脚本定时生成每队专用的标准化 JSONL，并在发布完整文件时原子替换。设置 `BLUE_BUSINESS_EXPORT_DIR` 挂载导出目录，再把 `BLUE_BUSINESS_LOG` 设为容器内的文件路径，如 `/data/business/honeypot.jsonl`。文件格式见下方契约。导出间隔和传输延迟应小于 Flag 锁定前的结算宽限期；开始评测前先发布首份文件。

## 迁移已有数据

停止旧进程并备份卷，核对账本中的 campaign 和蓝队 ID，再通过该队私有 env 文件中的 `BLUE_STATE_VOLUME` 和 `BLUE_EXPORT_VOLUME` 显式复用原卷。旧默认卷名为 `sysfield_blue-penalty-state` 和 `sysfield_blue-penalty-exports`。每个现存卷只能交给其所属队伍的项目。保留原账本版本及 publisher 状态，并通过平台扣分指令审计核对历史扣分。日常停机用 `down` 保留卷。

## 目标对账

Compose 为 publisher 启用 `--campaign-id --team-id --refresh-targets`。启动及每轮轮询均通过 `GET /v1/campaigns/{campaign_id}/b-score/targets` 读取并校验本队全部目标页，账本版本不变时也会对账。有效环境变动后，publisher 自动补齐行为绑定并移除退出计分的目标。检查点绑定通过平台的 objective 元数据校验，只有平台提供同对局、同 `progress_root` 的本队历史 assignment 别名时才会继承到替代环境。平台不公开 `progress_root`。具体错误处理和回执语义见下方契约。

## 赛中核对与赛后归档

发布返回 `202` 后，查看 B 榜 snapshot 的 `accepted_version`、`applied_version` 和 `status`。以 `applied_version` 确认后台已应用该版本。赛后保留全量观测导出、账本导出及平台扣分指令审计，供复算和核对。轮询仍以归档快照为单位拉取，按 `event_id` 去重，未启用跨快照增量拉取。

[蓝队告警扣分与 B 榜同步契约](../../docs/blue-team-penalty-contract.md)
