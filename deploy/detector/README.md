# Detection 与评分 Docker 部署

架构与限制见[检测指南](../../docs/concepts/detection.md)，评分契约见[蓝队扣分契约](../../docs/reference/blue-team-penalty-contract.md)。
gateway 和 worker reader 需要支持跨快照增量读取。复制本目录 `.env.example` 到私有配置，填写地址和比赛 ID。

## 一条命令（推荐）

每场比赛一套检测与评分，由 `./sysfield detector` 准备和启动，不需要手工写密钥文件或环境文件：

```sh
# 先用 --dry-run 看它要做什么，不改任何东西
./sysfield detector up <比赛 ID> --admin <已批准管理员的邮箱或用户 ID> --dry-run
./sysfield detector up <比赛 ID> --admin <管理员> --image sysfield-detector:<tag> \
  --platform-url http://<控制面地址>:<端口> --gateway-url http://<控制面地址>:<端口>
./sysfield detector status <比赛 ID>
./sysfield detector publish <比赛 ID> --confirm <比赛 ID>
./sysfield detector down <比赛 ID>            # 加 --purge-state 才会删除状态卷
```

`up` 做的事（都可以重复运行，已有的不会被改）：

1. 在 `<数据根>/detector/<比赛 ID>/` 创建 `secrets/` 和 `detector.env`，并生成自己产生的两个密钥 `detector-api-token`、`detector-cursor-key`。
2. 用一次性容器签发两张比赛级服务凭据，令牌直接写进密钥文件，不打印、不经过命令行参数（见[运维指南](../../docs/guides/detector-and-scorer.md#用命令行签发检测与评分凭据)）。`--admin` 必须是已批准的管理员，凭据按这位管理员的名义签发。
3. 先启动检测服务，等它健康，再以**预览模式**启动评分服务。已有的 `BSCORE_MODE`、端口不会被改动，所以重复运行不会把发布模式改回预览。
4. 提示下一步：在比赛成绩页把 B 榜发布方 `publisher` 设为 `scorer`，`accept_until` 不早于比赛结束。这一步需要管理员会话，命令做不了。

`publish` 只在评分报告**新鲜、没有错误、有目标**时才会切换，并且必须再输入一次比赛 ID；只重建评分服务。`status` 显示容器和评分报告摘要。
服务始终以镜像用户（10001）运行，只有组跟随密钥属主（非 root 运行命令时是你的组），所以状态卷可写、密钥可读。

下面是这条命令所做事情的手工等价做法，以及各个变量的含义。

## 控制面只监听回环时（lab 与加固部署）

默认的 `deploy/detector/compose.yaml` 把两个服务放在自己的 Compose 网络上，容器到不了控制面的 `127.0.0.1`。生产靠边缘 nginx 监听管理地址解决；**只监听回环**的部署改用宿主机网络，而不是把 API 或入口暴露到管理网：

```sh
# 一个只增加网络模式的覆盖文件（服务名与默认文件一致）
cat > /opt/sysfield/detector-lab.override.yaml <<'YAML'
services:
  detector:
    network_mode: host
    ports: !reset []
  scorer:
    network_mode: host
    ports: !reset []
    environment:
      BSCORE_DETECTOR_URL: http://127.0.0.1:8080
YAML

export DETECTOR_COMPOSE_FILES=/opt/sysfield/detector-lab.override.yaml
./sysfield detector up <比赛 ID> --admin <管理员> --image sysfield-detector:<tag> \
  --platform-url http://127.0.0.1:39888 --gateway-url http://<控制面管理地址>:39882
```

`DETECTOR_COMPOSE_FILES` 用 `:` 分隔，追加在默认文件之后，`up`/`status`/`publish`/`down` 都生效。走 `--platform-url http://127.0.0.1:39888` 时服务流量仍然经过那层审计入口，和生产的形状一致。

## 约定

- 配置只来自环境变量，密钥只来自文件（变量名以 `_FILE` 结尾），不进镜像和仓库。变量及缺省值见 `.env.example`。
- 镜像标签、部署目录名用同一个提交短 SHA。
- 一个工作负载一个服务身份。两个服务的密钥由 compose 顶层 `secrets:` 分别挂载，每个服务只拿自己的：

| 密钥文件（`DETECTOR_SECRET_DIR` 下） | 内容 | detector | scorer |
| --- | --- | :-: | :-: |
| `detector-platform-token` | 分析凭据，服务身份 `detector`，scope `analysis:observations:read` | ✓ | |
| `detector-api-token` | 检测服务查询 token，至少 32 字符 | ✓ | ✓ |
| `detector-cursor-key` | 游标签名密钥，至少 32 字符 | ✓ | |
| `scorer-platform-token` | 评分凭据，服务身份 `scorer`，scope `scoring:read` 和 `scoring:adjustment:write` | | ✓ |

文件用 `DETECTOR_UID`/`DETECTOR_GID`（缺省 10001）可读，建议 0640，目录 0750。两张平台凭据由管理员在管理页「服务凭据」签发，只绑定本场比赛，
名称建议 `<画像>-<比赛简称>`（如 `scorer-1120`），到期晚于 B 榜 `accept_until`。原文只在签发时显示一次，写进私有文件，不要贴进对话或日志。

## 容器内固定值

下列值写死在 compose 里，不是可配置项，也不要放进私有配置：

| 位置 | 值 | 说明 |
| --- | --- | --- |
| detector 状态目录 | `/data`（卷 `detector-state`） | SQLite 状态库、规则摘要 |
| scorer 状态目录 | `/data`（卷 `scoring-state`） | `report.json` |
| detector 容器内端口 | `8080` | 宿主端口由 `DETECTOR_HOST_PORT` 决定 |
| scorer 访问 detector | `http://detector:8080` | 同一 compose 项目内的服务名 |
| 密钥挂载位置 | `/run/secrets/<名字>` | 由 `*_TOKEN_FILE`、`DETECTOR_CURSOR_KEY_FILE` 指向 |
| 容器安全 | 只读根文件系统、`cap_drop: ALL`、`no-new-privileges` | 不要为了调试放宽 |

## 检测服务（手工做法）

```sh
docker compose --env-file /private/detector.env -p detector-match \
  -f deploy/detector/compose.yaml up -d --no-build detector
```

查询端口只绑定宿主 127.0.0.1（`DETECTOR_HOST_PORT`，默认 39920）。检查 `/v1/sources` 的逐代状态后再启用评分。
业务日志设置 `DETECTOR_BUSINESS_DIR`，并追加 `-f deploy/detector/compose.business.yaml`，以只读方式挂载 `/business`；
启用后缺少某代日志目录会阻止该目标结算。

## 评分服务（手工做法）

`scoring` profile 运行常驻的 `scorer`，每轮结束等待 `BSCORE_INTERVAL` 秒（缺省 3600，比赛中可设 300）。
它没有需要保住的本地状态，重启和重复执行都安全：发布使用确定性的 `request_id`，失败时保留平台上原有比例。

先预览再发布：

1. 管理员在比赛成绩页配置 B 榜发布方 `publisher` 为评分凭据的服务身份 `scorer`，以及不早于比赛结束的 `accept_until`。配置不可撤销。
2. 以 `BSCORE_MODE=preview`（缺省）启动：只读，不 POST，报告写入 `scoring-state` 卷的 `report.json`。核对每个目标的扣分。
   ```sh
   docker compose --env-file /private/detector.env -p detector-match \
     -f deploy/detector/compose.yaml --profile scoring up -d --no-build scorer
   ```
3. 确认无误后把 `BSCORE_MODE=publish` 写入私有配置，重建 `scorer`（`up -d --no-deps scorer`）。

`BSCORE_MODE` 只接受 `preview` 和 `publish`，其他值直接报错退出。

## 备份与删除

备份时先 stop，再复制数据卷和签名密钥 `detector-cursor-key`。`down` 保留状态，`down -v` 删除状态，仅供已确认废弃的测试实例使用。
