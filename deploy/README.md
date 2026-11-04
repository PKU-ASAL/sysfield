# 部署与实例边界

`deploy/compose.yaml` 是平台服务的唯一 Compose 定义，`deploy/config/` 保存静态配置。`deploy/dsh/` 是独立选手工具，不属于控制面实例。数据根、Compose project、数据库卷、Sysbox home、WireGuard 身份和服务凭据共同标识一个实例；只改 project 名不会迁移旧数据。

## 启动

```sh
cp .env.example .env
./cyberfield config-check --env-file .env
./cyberfield up --env-file .env
./cyberfield health
```

生产显式设置绝对 `CYBERFIELD_DATA_DIR`，保留固定 `CYBERFIELD_MASTER_KEY`、`CYBERFIELD_WG_PRIVATE_KEY` 和两端一致的 WireGuard 控制凭据。命令入口经 `scripts/instance.py` 核验实例选择；直接调用 Compose 时必须显式传环境文件和 project。旧路径或卷迁移先按[状态与恢复](../docs/operations.md)清点与备份，不复制到正在使用的目录。

`sysbox-api`、agent 和 CyberField 控制面按同一已验收协议版本部署；Sysbox API/agent 使用相同镜像。平台 API、Sysbox API 都只运行一个实例。宿主 Docker socket、网络设备和观测特权的实际挂载见 Compose 的 `x-cyberfield-host-access`；不要用普通容器网络隔离推断这些接口不可达。

## 前端发布

`deploy/images/web.Dockerfile` 构建 Astro 主站和比赛 UI。主站同时生成 `/benchmark/` 与 `/en/benchmark/`，评测工作区作为 React island 嵌入；`apps/benchmark` 的独立开发预览不部署。比赛 UI 保持在 `/match/`。共享 nginx 配置负责静态路由与 API 代理。使用不可变镜像标签或 digest 更新 `CYBERFIELD_WEB_IMAGE`；只更新页面时选择 `SERVICE=web`。

发布前运行 `pnpm build && pnpm test:sites`。主站多语言与主题属于静态内容，不需要后端会话；benchmark 当前为未发布结果展示。开发与样式边界见[前端指南](../docs/frontend.md)。

## 数据与备份

- `<data_root>/sysbox` 与 `campaigns/` 是持久状态；cache 中若有唯一制品副本也不能当临时垃圾删掉。
- 数据库、服务身份、Loki/Prometheus/Grafana 与 process-exporter 状态使用实例卷。project 更名会改变默认卷名。
- 离线备份必须同时核对两个数据库、Sysbox home、规范观测归档及 ownership、消费者游标、进程状态和配置的服务身份。`make backup-db` 只覆盖平台数据库，不等于完整恢复包。
- 备份包含密钥，使用受保护的独立存储和权限。恢复演练使用新实例，不能把克隆租约连向生产数据面。

详见[离线备份与恢复](../docs/operations.md)。

## 更新与清理

`./cyberfield deploy` 只重建所选服务，不自动代替数据库、Sysbox 或 WireGuard 的协调升级。运行镜像应使用已验收 digest；切换前核对能力、备份和未完成 journal，切换后验证 ready、provision、观测、归档及权威清理。见[镜像发布](../docs/operations.md)。

`campaign down`、`scenario down` 和实例 `reset` 是认证后的归档/清理工作流，不直接删数据库或强制删除 Sysbox 元数据。只在清理状态完成后认定运行资源释放。不要对未识别实例执行 reset，不以手工改 journal、lease 或迁移行替代恢复。

## 验证

`make test-db` 创建自动删除的一次性 PostgreSQL。真实 WireGuard、Sysbox、Tetragon 与 Firecracker 测试使用隔离实例和空闲专用宿主；本机 `cfwg0` 已存在时 E2E 会拒绝启动。Compose overlay 与参数位于 `tests/e2e/`，操作见 [E2E 指南](../tests/e2e/README.md)。

Prometheus/Loki/Grafana 只作为受限的内部观测服务；Web 的 `/grafana/` 由 nginx 代理。公开部署还需按实际主机网络验证管理端口和数据面隔离。历史发布与验收结果在[归档](../docs/archive/README.md)，不代表新实例已自动通过。

Observe deployments now require a dedicated persistent filesystem mounted at
`CYBERFIELD_DATA_DIR/campaigns`, with a matching volume marker and
`CYBERFIELD_OBS_VOLUME_ID`. An ordinary directory or system-disk bind mount
refuses sensor startup. Follow the [storage safety gate](../docs/operations.md#观测磁盘安全门槛)
before updating the pinned Tetragon image; never mount over unbacked evidence.

Optional `archive` profile runs one `cyberfield-archive` compressor with canonical
read-only mounts and a bounded `observation-consumers/archive` output directory.
Use `--profiles access observe archive` only after migration 024 and the updated
sensor image are installed. The default profiles do not start compression. This
stage retains all source JSONL and does not reclaim disk space; see the
[maintenance runbook](../docs/operations.md#本地压缩维护进程).
