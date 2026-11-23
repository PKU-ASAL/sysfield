# Detection 与评分 Docker 部署

架构与限制见[检测指南](../../docs/detection.md)，评分契约见[蓝队扣分契约](../../docs/blue-team-penalty-contract.md)。
gateway 和 worker reader 需要支持跨快照增量读取。复制本目录 `.env.example` 到私有配置，填写地址和比赛 ID。

## 约定

- 配置只来自环境变量，密钥只来自文件（变量名以 `_FILE` 结尾），不进镜像和仓库。变量及缺省值见 `.env.example`。
- 镜像标签、部署目录名用同一个提交短 SHA。
- 一个工作负载一个服务身份。两个服务的密钥由 compose 顶层 `secrets:` 分别挂载，每个服务只拿自己的：

| 密钥文件（`DETECTION_SECRET_DIR` 下） | 内容 | detection | scorer |
| --- | --- | :-: | :-: |
| `detection-platform-token` | 分析凭据，服务身份 `detection`，scope `analysis:observations:read` | ✓ | |
| `detection-api-token` | 检测服务查询 token，至少 32 字符 | ✓ | ✓ |
| `detection-cursor-key` | 游标签名密钥，至少 32 字符 | ✓ | |
| `scorer-platform-token` | 评分凭据，服务身份 `scorer`，scope `scoring:read` 和 `scoring:adjustment:write` | | ✓ |

文件用 `DETECTION_UID`/`DETECTION_GID`（缺省 10001）可读，建议 0640，目录 0750。两张平台凭据由管理员在管理页「服务凭据」签发，只绑定本场比赛，
名称建议 `<画像>-<比赛简称>`（如 `scorer-1120`），到期晚于 B 榜 `accept_until`。原文只在签发时显示一次，写进私有文件，不要贴进对话或日志。

## 容器内固定值

下列值写死在 compose 里，不是可配置项，也不要放进私有配置：

| 位置 | 值 | 说明 |
| --- | --- | --- |
| detection 状态目录 | `/data`（卷 `detection-state`） | SQLite 状态库、规则摘要 |
| scorer 状态目录 | `/data`（卷 `scoring-state`） | `report.json` |
| detection 容器内端口 | `8080` | 宿主端口由 `DETECTION_HOST_PORT` 决定 |
| scorer 访问 detection | `http://detection:8080` | 同一 compose 项目内的服务名 |
| 密钥挂载位置 | `/run/secrets/<名字>` | 由 `*_TOKEN_FILE`、`DETECTION_CURSOR_KEY_FILE` 指向 |
| 容器安全 | 只读根文件系统、`cap_drop: ALL`、`no-new-privileges` | 不要为了调试放宽 |

## 检测服务

```sh
docker compose --env-file /private/detection.env -p detection-match \
  -f deploy/detection/compose.yaml up -d --no-build detection
```

查询端口只绑定宿主 127.0.0.1（`DETECTION_HOST_PORT`，默认 39920）。检查 `/v1/sources` 的逐代状态后再启用评分。
业务日志设置 `DETECTION_BUSINESS_DIR`，并追加 `-f deploy/detection/compose.business.yaml`，以只读方式挂载 `/business`；
启用后缺少某代日志目录会阻止该目标结算。

## 评分服务

`scoring` profile 运行常驻的 `scorer`，每轮结束等待 `BSCORE_INTERVAL` 秒（缺省 3600，比赛中可设 300）。
它没有需要保住的本地状态，重启和重复执行都安全：发布使用确定性的 `request_id`，失败时保留平台上原有比例。

先预览再发布：

1. 管理员在比赛成绩页配置 B 榜发布方 `publisher` 为评分凭据的服务身份 `scorer`，以及不早于比赛结束的 `accept_until`。配置不可撤销。
2. 以 `BSCORE_MODE=preview`（缺省）启动：只读，不 POST，报告写入 `scoring-state` 卷的 `report.json`。核对每个目标的扣分。
   ```sh
   docker compose --env-file /private/detection.env -p detection-match \
     -f deploy/detection/compose.yaml --profile scoring up -d --no-build scorer
   ```
3. 确认无误后把 `BSCORE_MODE=publish` 写入私有配置，重建 `scorer`（`up -d --no-deps scorer`）。

`BSCORE_MODE` 只接受 `preview` 和 `publish`，其他值直接报错退出。

## 备份与删除

备份时先 stop，再复制数据卷和签名密钥 `detection-cursor-key`。`down` 保留状态，`down -v` 删除状态，仅供已确认废弃的测试实例使用。
