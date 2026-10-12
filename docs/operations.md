# 运维指南

本文覆盖单实例部署、比赛运行、环境诊断、观测导出和恢复。

## 配置与部署

从 `.env.example` 创建受保护的 `.env`，配置数据根、Compose project、主密钥、两个数据库、Sysbox、WireGuard、认证模式、Tetragon、Loki、Grafana 和 Prometheus。

本地认证模式首次启动需要 `LOCAL_ADMIN_USERNAME` 和 `LOCAL_ADMIN_PASSWORD`。管理员写入数据库后，应从部署环境移除初始密码。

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

## 比赛运行

```sh
./cyberfield scenario import --dir ./my-scenario
./cyberfield campaign up -f campaigns/my-offensive.yaml
./cyberfield campaign status -f campaigns/my-offensive.yaml
./cyberfield campaign down -f campaigns/my-offensive.yaml
```

Offensive 建队时创建一个 Match 和全部题目环境；比赛开放后红队首次登录激活环境。管理员在 Match 页管理观察者，在环境页管理具体 Assignment 的启动、停止和重置。

Adversarial 在 Match 页选择固定红蓝席位和题目集合。创建后席位和环境集合不再改变；蓝队观测权限覆盖该 Match 的全部环境。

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

## 备份与恢复

完整备份同时包含 CyberField 和 Sysbox PostgreSQL、`campaigns/` 观测归档与 ownership、`observation-consumers/` 状态、Sysbox home、服务身份和配置。

```sh
make backup-db BACKUP_DIR=/private/backup
```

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
