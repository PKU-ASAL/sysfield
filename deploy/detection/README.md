# Detection Docker 部署

架构与限制见[检测指南](../../docs/detection.md)。gateway 和 worker reader
需要支持跨快照增量读取。复制本目录 `.env.example` 到私有配置并填写地址和比赛 ID。

`DETECTION_SECRET_DIR` 包含 `analysis`（本场分析 token）、`query` 和 `cursor`
（各至少 32 字符）。评分 profile 另需 `admin-session` 与 `publisher`。
目录与文件须让 UID/GID 10001 可读，建议文件 0640、目录 0750。凭据通过私有
文件挂载，两个命名卷分别保存检测状态和评分报告。

```sh
docker compose --env-file /private/detection.env -p detection-match \
  -f deploy/detection/compose.yaml up -d --build detection
```

查询端口默认只绑定宿主 127.0.0.1:39920。远程使用实例受控 HTTPS 入口。
检查 `/v1/sources` 的逐代状态，再配置比赛 publisher 和 `accept_until`。

```sh
docker compose --env-file /private/detection.env -p detection-match \
  -f deploy/detection/compose.yaml --profile scoring run --rm bscore --once
docker compose --env-file /private/detection.env -p detection-match \
  -f deploy/detection/compose.yaml --profile scoring up -d bscore
```

评分启动即执行，之后每轮结束等待默认 3600 秒。停用同目标旧 publisher 后再
启用。业务日志设置 `DETECTION_BUSINESS_DIR`，并追加
`-f deploy/detection/compose.business.yaml`，以只读方式挂载 `/business`。
启用后缺少某代日志目录会阻止该目标结算，真实空日志文件可以正常提交零告警。
规范见检测指南。

备份时先 stop，再复制数据卷和签名密钥。`down` 保留状态，`down -v` 删除状态，
仅供已确认废弃的测试实例使用。
