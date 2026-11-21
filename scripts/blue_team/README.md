# 蓝队告警与扣分工具

本目录同时含现行评分器（`detection_bscore.py`，v2 策略）和更早的离线账本链路（v1 策略）。现行接入契约见 [`docs/blue-team-penalty-contract.md`](../../docs/blue-team-penalty-contract.md)。

离线规则链路：

```text
业务 JSONL ──> business_rules.py ──┐
                                   ├─> alert_scoring.py ──> penalty_contract.py
主机 JSONL ──> telemetry_rules.py ─┘
```

本离线链路使用 v1 策略，行为类别的最大扣分为 30%；比赛中的 B 榜由独立告警服务和 `detection_bscore` 按 v2 策略计算（行为类 25%、业务合计 35%、总计 60%），见契约文档。业务告警必须带 `checkpoint_id` 才能写入检查点账本；行为告警只能写入 `competition` 累计账本。

启动轮询服务：

```bash
python -m scripts.blue_team.penalty_contract \
  --state /data/blue-penalty/campaign-01-team-a.json \
  --campaign-id campaign-01 --team-id team-a \
  --listen 0.0.0.0:39910
```

`penalty_worker` 是定时调度入口。它每隔 30 秒读取输入，运行两个规则模块，默认等待 60 秒结算延迟后再按 `window_id` 把已关闭窗口写入账本；重复读取同一归档不会重复扣分。每个业务告警必须带自己的 `checkpoint_id`，多 flag 输入要提供分数映射，避免把一个文件里的多个 flag 误归到同一题：

采集器脚本定时导出标准化 JSONL，使用 `--business-log` 读取。蜜罐交互和显式告警格式见契约文档。

现有历史业务日志若没有 Flag 字段，worker 不会自动猜测归属，而是把告警写到 `ledger.unattributed.jsonl` 隔离文件，等待题目适配映射后再评测。

```bash
cat >/data/blue-penalty/checkpoint-scores.json <<'JSON'
{"flag-01": 100, "flag-02": 150}
JSON
python -m scripts.blue_team.penalty_worker \
  --state /data/blue-penalty/campaign-01-team-a.json \
  --campaign-id campaign-01 --team-id team-a \
  --business-log /data/exports/access.jsonl \
  --telemetry-event /data/exports/events.jsonl \
  --checkpoint-scores /data/blue-penalty/checkpoint-scores.json \
  --competition-base-score 1000 --settle-delay 60 --interval 30
```

如果输入来自 sysfield 观测导出接口，可以让同一个 worker 负责拉取、归一化和评测。导出响应是带 `event` 外层和 `checkpoint` 尾帧的 NDJSON；`export_client` 会拆开外层、按 `event_id` 去重并保存游标：
观测导出需要带 `observations:export` 凭据；把凭据放进 `SYSFIELD_OBSERVATION_EXPORT_TOKEN` 环境变量，不要写进命令行或账本：

```bash
export SYSFIELD_OBSERVATION_EXPORT_TOKEN='scoped-observation-export-token'
```


```bash
python -m scripts.blue_team.penalty_worker \
  --state /data/blue-penalty/campaign-01-team-a.json \
  --campaign-id campaign-01 --team-id team-a \
  --export-url 'https://sysfield.example/v1/assignments/assign-01/observations/export?generation=2' \
  --export-state /data/blue-penalty/export-state.json \
  --export-output-dir /data/blue-penalty/exports \
  --checkpoint-scores /data/blue-penalty/checkpoint-scores.json \
  --competition-base-score 1000 --settle-delay 60 --interval 30
```

规则 worker 通过 `POST /v1/blue/penalty/windows` 提交已关闭窗口；平台侧适配器通过 `GET /v1/blue/penalty?version=N` 轮询一个账本版本，必要时通过 `GET /v1/blue/penalty/export` 导出完整快照。它只把比例、原因和目标上下文提交给 B 榜，不把原始告警推入平台。重复窗口和重复告警 ID 是幂等的；扣分原因和证据引用保存在账本 `reasons`/`alerts` 中。

## 发布到 sysfield B 榜

`platform_publisher` 是账本和 sysfield 之间的唯一适配层。它不读取原始告警，也不重新计算规则，只轮询账本版本，把每个 `checkpoint` 转成带 `objective_key` 的 B 榜指令，把 `competition` 转成环境默认指令。每个目标使用账本版本作为单调 `version`，发布请求使用稳定 `request_id`，网络失败后重试不会重复扣分。

先把平台返回的当前 assignment 上下文写入目标映射；`assignment_id`、`scenario_revision_id` 和 `generation` 必须来自当前环境，不能手填一个旧代次：

```bash
cp scripts/blue_team/target-map.example.json /data/blue-target-map.json
export SYSFIELD_BSCORE_TOKEN='绑定当前 campaign_id 和蓝席 team_id 的 scoring:adjustment:write 服务凭据'
```

启动账本服务和发布器：

```bash
python -m scripts.blue_team.penalty_contract \
  --state /data/blue-penalty/campaign-01-team-a.json \
  --campaign-id campaign-01 --team-id team-a \
  --listen 0.0.0.0:39910

python -m scripts.blue_team.platform_publisher \
  --ledger-url http://127.0.0.1:39910/v1/blue/penalty \
  --platform-url https://sysfield.example \
  --target-map /data/blue-target-map.json \
  --state /data/blue-penalty/publisher-state.json \
  --campaign-id campaign-01 --team-id team-a --refresh-targets \
  --interval 30
```

B 榜对带 `objective_key` 的指令使用该目标自身的比例。发布器为 checkpoint 提交 `1 - (1 - 业务比例) * (1 - 行为比例)`，为环境默认目标提交行为比例。`--final-only` 将行为扣分推迟到 `finalize=true`，默认在窗口结算后同步当前行为比例。

刷新模式每轮完整读取该队目标，包括账本版本未变时。它为每个有效 assignment 补齐唯一的 `scope=competition` 绑定，并保留静态检查点映射。只有平台确认同队、同对局、同根的历史 assignment 别名才允许迁移检查点绑定。无法解析的检查点会报错，其余目标可继续发布。

每条成功回执立即写入该队的状态文件，失败目标留待后续轮询。目标上下文冲突每轮最多触发一次额外刷新，只有失败指令的目标上下文变化才重试。限流会暂停本轮提交，按平台提示或轮询间隔继续。`202` 表示接收成功，实际应用以 B 榜 snapshot 为准。
