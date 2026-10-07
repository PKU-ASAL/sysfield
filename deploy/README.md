# 部署与实例边界

平台服务定义在 `compose.yaml`，静态配置在 `config/`，Go 镜像在 `images/`，容器辅助脚本在 `scripts/`。`dsh/` 是独立选手工具。运行数据不写入 deploy。

## 启动入口

```sh
cp .env.example .env
# 配置主密钥、固定 WG 身份、控制凭据、认证和 Grafana 密码
./cyberfield config-check --project cyberfield --env-file .env
./cyberfield up --project cyberfield --env-file .env
```

CLI 的服务命令使用 Make，Make 使用 `scripts/compose.py`，共同由 `scripts/instance.py` 解析实例。直接执行 Compose 时必须显式提供环境文件和绝对 `CYBERFIELD_DATA_DIR`。不要把运行值复制进版本控制。

默认启用 access、observe。只启动基础服务使用 `./cyberfield up --profiles` 或 `make up PROFILES=`。基础服务没有显式 Linux capabilities/host namespaces，但 **sysbox-api、resource-exporter 仍挂载 Docker socket**；能力清单见 `x-cyberfield-host-access`。完全不访问本机 Docker 的部署需要外部 Sysbox，并单独验收。

第一阶段每台宿主仅运行一个数据面；项目名、随机端口和独立数据库不足以隔离固定 cfwg0、overlay 和防火墙规则。E2E 使用专用 runner。端口/网段修改必须配套验证防火墙，尤其 dsh 管理端口拒绝规则仍有固定约定。

## 数据位置

- 开发默认 `<repo>/.cyberfield/<project>/`；生产显式设置绝对 `CYBERFIELD_DATA_DIR`。
- `<data_root>/sysbox`：Agent 身份、workspace、run 记录，不是缓存。
- `<data_root>/cache/sysbox`：制品缓存，唯一制品副本不可当垃圾删除。
- `<data_root>/campaigns`：比赛日志及原有 `observations/<topology>` 布局。
- 数据库、服务身份和遥测继续用项目命名卷。**更换 project 会改变默认卷名**，不是无损迁移。
- 备份目录约定为 `<repo>/.cyberfield-backups/<project>`；生产另设受控独立存储。

旧 `../.cyberfield` 相对路径及冲突的 SYSBOX 路径会报错。检测到 `deploy/sysbox/.sysbox/api` 时，启动要求经过复制工具验证的迁移记录和实际目标目录；只创建空目录不能冒充迁移。参见 [状态与恢复](../docs/operations/state-and-recovery.md)。本次更新没有搬动本机运行数据。

## 清理语义变更

`reset`、`campaign clean`、`scenario clean` 现在走认证后的归档 API，等待 `cleanup_state=complete`。不直接删除 Docker/Sysbox 元数据，不截断数据库；**成绩、身份和历史保留**。同名比赛仍存在，不应把 clean 当成重新使用原 ID 的手段。

```sh
./cyberfield reset --project cyberfield --env-file .env --api-url https://your-platform.example
```

reset 要求浏览器超级管理员会话（受保护的 `CYBERFIELD_COOKIE_FILE`），通过正常登录入口发送 Origin/CSRF。服务端报告 project 和控制面容器 hostname，后者与所选 Compose 容器 ID 校验。不同主机即使 project 同名也无法通过。自定义容器 hostname 和非 Compose 部署不支持此自动维护入口；拒绝时不会回退到前缀清理。E2E service token 不能冒充实例级全量管理员。

## E2E

`tests/e2e/compose.override.yaml` 只保存测试差异，参数位于 `tests/e2e/env/e2e.env`。要求 Compose **2.24.4 或更新**，测试使用 `!override` 替换存储，防止命名卷与 tmpfs 意外并存。

harness 清除继承的生产参数，注入测试凭据/路径/端口，使用同一 argv 入口加载基础文件与 overlay。DSH 固定网络必须带本次测试 ownership label；无法确认归属就拒绝使用/删除。

`make test-db` 只创建一次性 PostgreSQL 项目，运行集成用例后清理。完整网络/观测验收不能由数据库或配置解析测试替代。

## 健康与观测

- `/health`：进程存活。
- `/ready`：控制面初始化完成后的数据库可达性，失败不输出连接细节。
- 比赛 smoke：独立验证 Sysbox、接入、flag、计分和回收。
- 观测专项：独立验证 Tetragon→文件/Loki→gateway，普通比赛 E2E 不代表它通过。

运行观测专项使用 `make test SUITE=e2e-observability`，实机结果与覆盖边界见 [观测验收](../docs/operations/2026-09-30-observability-acceptance.md)。process-exporter 读取 obs 已提交归档，并把消费位置与存活状态原子保存到专用卷；消费失败时 health/metrics 返回 503，恢复后补消费停机期间记录。

容器日志每文件 10 MiB、保留 3 个；Prometheus 默认 15 天/5 GB，使用 `PROMETHEUS_RETENTION_TIME`、`PROMETHEUS_RETENTION_SIZE` 调整。obs 原始文件默认 64 MiB 分卷、最多 64 个打开文件；旧分卷保留，不自动删除证据。分卷不是总磁盘上限，运维须另定归档策略。

观测现已从稳定命名的 JSONL 分段自动补发，收到 Loki 成功响应后原子保存字节检查点，collector 重启后继续。部署允许 Loki 接收旧样本，按 segment 分流避免新段阻断旧段回放。独立 writer 身份登记 observations 目录引用，权限与 sampler 身份隔离。升级需同步更新控制面、obs、Loki 配置及新增身份卷；旧原文仍会被扫描。详见 [持久投递设计](../docs/design/observation-delivery.md)。
