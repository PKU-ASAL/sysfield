# 运维指南

本文覆盖单实例部署、比赛运行、环境诊断、观测导出和恢复。

## 配置与部署

从 `.env.example` 创建受保护的 `.env`，配置数据根、Compose project、主密钥、两个数据库、Sysbox、WireGuard、认证模式、Tetragon、Loki、Grafana 和 Prometheus。

本地认证模式首次启动需要 `LOCAL_ADMIN_USERNAME` 和 `LOCAL_ADMIN_PASSWORD`。管理员写入数据库后，应从部署环境移除初始密码。

`POST /auth/local/password` 修改本地管理员密码。当前密码错误返回 400，保留当前会话；会话无效返回 401。修改成功返回 204，并清除原会话。

```sh
./cyberfield config-check --project cyberfield --env-file .env
./cyberfield up --project cyberfield --env-file .env
./cyberfield health
./cyberfield status --project cyberfield --env-file .env
```

更新应用服务：

```sh
./cyberfield deploy --project cyberfield --env-file .env
```

发布前确认源码提交、镜像 digest、迁移状态和未完成资源 journal。控制器和 Sysbox API 各运行一个实例。

本版本的 `019_match_aggregate.sql` 要求比赛数据库中没有 Campaign；因此升级到本版本要使用全新比赛数据库和实例数据根。旧实例若仍有比赛记录，应保持在兼容版本上读取或先做离线备份；不要删除迁移、journal 或比赛行来强行通过迁移。本版本不导入旧比赛历史。

平台独立的“赛题列表”管理全局版本。比赛“赛题与环境 → 赛题”页在待开赛和进行中均支持导入、或从全场移除赛题，至少保留一道。Offensive 导入可选择现有 Match；Adversarial 导入只加入比赛赛题，再到对局页为指定 Match 添加。任一队伍仍活跃、重置或暂停中时会拒绝移除，提示阻塞对局和环境。全部休眠后可选择保留成绩或不计成绩。移除后选手不能再查看该题及其观测，管理端仍可查看历史；审计数据始终保留。等待后台清理完成后可重新导入。Offensive 在导入时选择“恢复进度和成绩”或“重新开始”；Adversarial 在向原对局添加该题时选择。新环境由选手主动激活。

## 比赛运行

```sh
./cyberfield scenario import --dir ./my-scenario
./cyberfield campaign up -f campaigns/my-offensive.yaml
./cyberfield campaign status -f campaigns/my-offensive.yaml
./cyberfield campaign down -f campaigns/my-offensive.yaml
```

重置申请或审批被拒绝时，响应的 `code` 区分未开赛、已结束、环境休眠、禁用选手申请、次数用尽、冷却中和已有申请等原因。管理员直接发起重置仍不受选手次数和冷却限制；审批选手申请时仍检查选手额度。接口的 `error` 直接返回具体中文原因，前端不再维护英文错误或原因码到文案的映射。

Offensive 建队时创建一个 Match 和全部题目环境；比赛开放后红队首次登录激活环境。管理员在 Match 页管理观察者，在环境页管理具体 Assignment 的启动、停止和重置。

Adversarial 在对局页选择固定红蓝席位和初始赛题。每组红蓝配对只创建一个 Match；已有对局通过“添加赛题”追加比赛中已有的赛题。固定席位不再改变，赛题页的“从比赛移除”作用于全部对局；蓝队观测权限覆盖该 Match 当前未移除的环境。

归档保留成绩、事件和观测。`assignment_cleanup=complete` 表示对应环境、接入和拓扑已释放。

## 资源执行与诊断

资源执行使用持久 journal。Apply 固定 revision、输入摘要、key 和 deadline；未知受理复用原 payload。Destroy 只有在运行完成且权威库存为空时才结束。

```sh
python3 scripts/runtime_recovery.py \
  --project cyberfield \
  --env-file /absolute/path/to/instance.env \
  --sysbox-url http://127.0.0.1:39876 \
  --limit 10 \
  --evidence /absolute/private/runtime-evidence.json
```

退出码 0 表示检查完成；2 表示存在未知、变化或不完整证据。修复供给后使用同一兼容版本恢复，保留 journal 和资源所有权。

## 观测查询与导出

Grafana Explore 提供 Loki 在线查询。蓝席 API：

```text
GET /v1/assignments/{assignment_id}/observations/stream
```

支持纳秒 `start`、`end`，时间范围最长 24 小时；使用不透明 cursor 继续分页。

完整取证使用：

```text
GET /v1/assignments/{assignment_id}/observations/export
```

导出按归档 manifest 读取。每个 NDJSON chunk 收到 `type=checkpoint` 后才确认，`complete=true` 才表示整个快照完成。

```sh
python3 scripts/observation_export.py \
  --base-url https://your-platform.example \
  --assignment assign-example \
  --token-file /private/path/to/read-token \
  --output /private/path/to/export
```

管理员通过 Grafana 查看所有 Match；蓝队只能查看当前绑定 Match 的租户。

### 已归档比赛取证包

只有 Campaign 已归档且全部 Assignment 的 `assignment_cleanup=complete` 时，管理员才能在比赛列表选择“导出归档”。关闭再打开弹窗会恢复已有任务；同场未失败的任务不会重复生成，失败后可以重试。后台任务生成不可变 ZIP，包含比赛配置、Match 与席位、Assignment、成绩、生命周期事件、重置记录，以及每个 generation 的规范观测原始 manifest 和 segment。任务的 `ready` 状态同时提供 ZIP 字节数与 SHA-256；缺失、截断或不合法的观测会使任务失败。

任务完成后，在管理端生成有效期 10 分钟、仅用于该任务的下载凭据，并保存到私有文件。CLI 支持 HTTP Range 续传，完整下载后按响应 ETag 校验整包 SHA-256：

```sh
python3 scripts/archive_export.py \
  --base-url https://your-platform.example \
  --export-id <任务 UUID> \
  --token-file /private/path/to/export-token \
  --output /private/path/to/campaign-export.zip
```

中断后再次执行同一命令；凭据过期时在管理端重新生成，保留 `.part` 文件即可续传。ZIP 内 `manifest.json` 列出每个条目的字节数和 SHA-256。导出包不包含 token 原文、WireGuard 私钥或数据库凭据。

## 备份与恢复

完整离线备份同时包含 CyberField 和 Sysbox PostgreSQL、`campaigns/` 观测归档与 ownership、`observation-consumers/` 状态、`exports/` 已完成取证包、Sysbox home、服务身份和配置。先停止所选实例所有非数据库写入服务，再对明确归属的实例运行：

```sh
./cyberfield state backup --project cyberfield --env-file /absolute/path/to/instance.env --destination /absolute/private/new-backup
./cyberfield state verify --source /absolute/private/new-backup
```

`make backup-db BACKUP_DIR=/private/backup` 只导出 CyberField 平台 PostgreSQL，不是完整实例备份。备份含受保护身份，必须保存在私有目录；校验通过后仍需独立实例恢复演练。

恢复使用独立实例。导入数据库、Sysbox home、观测归档和服务身份后，验证比赛、席位、成绩、观测和接入。

## 验证

```sh
make build
make check
go test ./... -count=1
make test-db
python3 -m pytest tests/python tests/e2e/unit -q
npm --prefix web run test:browser
```

真实 Docker、Sysbox、WireGuard 和 Tetragon E2E 在隔离且空闲的专用主机上串行运行。
